package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV62AddsDailyReportsToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v61.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:61], ";\n") + `; PRAGMA user_version = 61;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1), (3, 'c@example.test', 1), (4, 'd@example.test', 1);
		INSERT INTO allowed_emails(email, added_at) VALUES ('a@example.test', 1), ('b@example.test', 1), ('c@example.test', 1), ('d@example.test', 1);
		INSERT INTO workspaces(id, name, created_at) VALUES (1, 'W', 1), (2, 'X', 1);
		INSERT INTO user_groups(id, name, created_at) VALUES (1, 'G', 1);
		INSERT INTO user_group_members(group_id, user_id) VALUES (1, 3), (1, 2);
		INSERT INTO workspace_members(workspace_id, user_id) VALUES (1, 1), (1, 2), (2, 2), (2, 4);
		INSERT INTO workspace_members(workspace_id, group_id) VALUES (1, 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	do := func(query string) {
		t.Helper()
		if _, err := d.Exec(query); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	text := func(want, query string) {
		t.Helper()
		var got string
		if err := d.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q %v, want %q", query, got, err, want)
		}
	}
	access := `SELECT COALESCE(group_concat(x, ' '), '') FROM (SELECT report_id || ':' || user_id || ':' || from_day AS x FROM daily_report_access ORDER BY 1)`
	people := `SELECT COALESCE(group_concat(x, ' '), '') FROM (SELECT report_id || ':' || user_id AS x FROM daily_report_people ORDER BY 1)`
	state := `SELECT group_concat(id || ':' || author_left || ':' || (stopped_at IS NOT NULL) || ':' || (next_at IS NULL), ' ') FROM (SELECT * FROM daily_reports ORDER BY id)`
	do(`INSERT INTO daily_reports(id, workspace_id, title, author_id, zone, minute, weekdays, questions, next_at, stopped_at, created_at) VALUES
			('old', NULL, 'A', 3, 'UTC', 60, 127, '["?"]', NULL, 5, 1), ('team', NULL, 'A', 3, 'UTC', 60, 127, '["?"]', 9, NULL, 1),
			('ws', 1, 'B', 3, 'UTC', 60, 127, '["?"]', 9, NULL, 1), ('x', 2, 'C', 4, 'UTC', 60, 127, '["?"]', 9, NULL, 1);
		INSERT INTO daily_report_people(report_id, user_id, from_day) VALUES ('team', 2, '2026-01-01'), ('team', 3, '2026-01-01'), ('ws', 2, '2026-01-01'), ('ws', 3, '2026-01-01'), ('x', 2, '2026-01-01');
		INSERT INTO daily_report_days(report_id, day, questions, ends_at) VALUES ('ws', '2026-01-01', '["?"]', 9);
		INSERT INTO daily_report_answers(report_id, day, user_id, answers, version) VALUES ('ws', '2026-01-01', 2, '["x"]', 1), ('ws', '2026-01-01', 3, '["y"]', 1)`)
	text("old:3: team:2:2026-01-01 team:3: ws:2:2026-01-01 ws:3: x:2:2026-01-01 x:4:", access)
	do(`DELETE FROM workspace_members WHERE workspace_id = 1 AND user_id = 2`)
	text("team:2 team:3 ws:2 ws:3 x:2", people)
	do(`DELETE FROM user_group_members WHERE user_id = 2`)
	text("team:2 team:3 ws:3 x:2", people)
	text("old:0:1:1 team:0:0:0 ws:0:0:0 x:0:0:0", state)
	do(`DELETE FROM user_groups WHERE id = 1; INSERT INTO workspace_members(workspace_id, user_id) VALUES (1, 3)`)
	text("team:2 team:3 x:2", people)
	text("old:0:1:1 team:0:0:0 ws:1:1:1 x:0:0:0", state)
	text("old:3: team:2:2026-01-01 team:3: x:2:2026-01-01 x:4:", access)
	do(`DELETE FROM allowed_emails WHERE email = 'c@example.test'; INSERT INTO allowed_emails(email, added_at) VALUES ('c@example.test', 2)`)
	text("old:1:1:1 team:1:1:1 ws:1:1:1 x:0:0:0", state)
	text("team:2:2026-01-01 x:2:2026-01-01 x:4:", access)
	text("2", `SELECT count(*) FROM daily_report_answers`)
	do(`DELETE FROM workspace_members WHERE workspace_id = 2 AND user_id = 4`)
	text("old:1:1:1 team:1:1:1 ws:1:1:1 x:1:1:1", state)
	do(`INSERT INTO daily_reports(id, title, author_id, zone, minute, weekdays, questions, next_at, created_at) VALUES ('y', 'A', 1, 'UTC', 60, 127, '["?"]', 9, 1); DELETE FROM users WHERE id = 1`)
	text("1:1:1", `SELECT author_left || ':' || (stopped_at IS NOT NULL) || ':' || (next_at IS NULL) FROM daily_reports WHERE id = 'y'`)
	do(`DELETE FROM users WHERE id = 2; DELETE FROM workspaces WHERE id = 1`)
	text("0:0:4", `SELECT (SELECT count(*) FROM daily_report_answers) || ':' || (SELECT count(*) FROM daily_report_days) || ':' || (SELECT count(*) FROM daily_reports)`)
}

func TestDailyReportsStillEndWithAMembershipAfterAllMigrations(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for name, table := range map[string]string{"daily_report_left_team": "allowed_emails", "daily_report_left_workspace": "workspace_members", "daily_report_left_group": "user_group_members",
		"daily_report_author_gone": "daily_reports", "daily_report_author_left": "daily_reports", "daily_report_access": "daily_report_access"} {
		var on string
		if err := d.QueryRow(`SELECT tbl_name FROM sqlite_master WHERE type IN ('trigger', 'view') AND name = ?`, name).Scan(&on); err != nil || on != table {
			t.Errorf("%s is on %q, want %q: %v; a migration that rebuilds the table must create it again", name, on, table, err)
		}
	}
}
