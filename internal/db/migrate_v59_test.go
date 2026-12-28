package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV59AddsTimeChoicesToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v58.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:58], ";\n") + `; PRAGMA user_version = 58;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1), (3, 'c@example.test', 1), (4, 'd@example.test', 1);
		INSERT INTO allowed_emails(email, added_at) VALUES ('a@example.test', 1), ('b@example.test', 1), ('c@example.test', 1), ('d@example.test', 1);
		INSERT INTO workspaces(id, name, created_at) VALUES (1, 'W', 1), (2, 'X', 1);
		INSERT INTO user_groups(id, name, created_at) VALUES (1, 'G', 1);
		INSERT INTO user_group_members(group_id, user_id) VALUES (1, 3), (1, 2);
		INSERT INTO workspace_members(workspace_id, user_id) VALUES (1, 1), (1, 2), (2, 2);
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
			t.Errorf("%s = %s %v, want %s", query, got, err, want)
		}
	}
	people := `SELECT COALESCE(group_concat(x, ' '), '') FROM (SELECT choice_id || ':' || user_id AS x FROM time_choice_people ORDER BY 1)`
	do(`INSERT INTO time_choices(id, workspace_id, title, author_id, zone, minutes, starts, closes_at, created_at) VALUES
			('team', NULL, 'A', 1, 'UTC', 60, '[1]', 2, 1), ('ws', 1, 'B', 1, 'UTC', 60, '[1]', 2, 1), ('x', 2, 'C', 4, 'UTC', 60, '[1]', 2, 1);
		INSERT INTO time_choice_people(choice_id, user_id, answers) VALUES ('team', 2, 'yes'), ('team', 3, 'yes'), ('ws', 2, 'yes'), ('ws', 3, 'no'), ('x', 2, 'no')`)
	text("team:1 team:2 team:3 ws:1 ws:2 ws:3 x:2", `SELECT group_concat(x, ' ') FROM (SELECT choice_id || ':' || user_id AS x FROM time_choice_access ORDER BY 1)`)
	do(`DELETE FROM workspace_members WHERE workspace_id = 1 AND user_id = 2`)
	text("team:2 team:3 ws:2 ws:3 x:2", people)
	do(`DELETE FROM user_group_members WHERE user_id = 2`)
	text("team:2 team:3 ws:3 x:2", people)
	do(`DELETE FROM user_groups WHERE id = 1`)
	text("team:2 team:3 x:2", people)
	do(`DELETE FROM allowed_emails WHERE email = 'c@example.test'; INSERT INTO allowed_emails(email, added_at) VALUES ('c@example.test', 2)`)
	text("team:2 x:2", people)
	do(`INSERT INTO team_events(id, title, zone, start_at, end_at, last_day, seen_from, seen_to, updated_at) VALUES ('e', 'E', 'UTC', 1, 2, '1970-01-01', 1, 2, 1);
		UPDATE time_choices SET event_id = 'e', chosen = 1, closed_at = 1 WHERE id = 'team'; DELETE FROM team_events; DELETE FROM users WHERE id IN (1, 2); DELETE FROM workspaces WHERE id = 2`)
	text("team:1:1:1 ws:0:1:1", `SELECT group_concat(id || ':' || chosen || ':' || (closed_at IS NOT NULL) || ':' || (event_id IS NULL AND author_id IS NULL), ' ') FROM (SELECT * FROM time_choices ORDER BY id)`)
	text("", people)
}

func TestAnswersAboutTimesAreStillCleanedUpAfterAllMigrations(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for name, table := range map[string]string{"time_choice_left_team": "allowed_emails", "time_choice_left_workspace": "workspace_members",
		"time_choice_left_group": "user_group_members", "time_choice_author_gone": "time_choices", "time_choice_author_left": "time_choices", "time_choice_decider_left": "time_choice_people", "time_choice_access": "time_choice_access"} {
		var on string
		if err := d.QueryRow(`SELECT tbl_name FROM sqlite_master WHERE type IN ('trigger', 'view') AND name = ?`, name).Scan(&on); err != nil || on != table {
			t.Errorf("%s is on %q, want %q: %v; a migration that rebuilds the table must create it again", name, on, table, err)
		}
	}
}
