package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV64AddsReadingPathsToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v63.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:63], ";\n") + `; PRAGMA user_version = 63;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1), (3, 'c@example.test', 1), (4, 'd@example.test', 1);
		INSERT INTO allowed_emails(email, added_at) VALUES ('a@example.test', 1), ('b@example.test', 1), ('c@example.test', 1), ('d@example.test', 1);
		INSERT INTO workspaces(id, name, created_at) VALUES (1, 'W', 1), (2, 'X', 1);
		INSERT INTO user_groups(id, name, created_at) VALUES (1, 'G', 1), (2, 'H', 1);
		INSERT INTO user_group_members(group_id, user_id) VALUES (1, 3), (1, 2), (2, 2);
		INSERT INTO workspace_members(workspace_id, user_id) VALUES (1, 1), (1, 2), (2, 2);
		INSERT INTO workspace_members(workspace_id, group_id) VALUES (1, 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 'P', 1, 1, 1), ('p2', 1, 'Q', 1, 1, 1)`); err != nil {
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
	const people = `SELECT COALESCE(group_concat(x, ' '), '') FROM (SELECT path_id || ':' || user_id AS x FROM path_people ORDER BY 1)`
	const leads = `SELECT COALESCE(group_concat(x, ' '), '') FROM (SELECT path_id || ':' || user_id AS x FROM path_leads ORDER BY 1)`
	const ticks = `SELECT COALESCE(group_concat(x, ' '), '') FROM (SELECT step_id || ':' || user_id AS x FROM path_ticks ORDER BY 1)`
	do(`INSERT INTO paths(id, workspace_id, title, author_id, created_at) VALUES ('team', NULL, 'A', 1, 1), ('ws', 1, 'B', 1, 1), ('x', 2, 'C', 2, 1);
		INSERT INTO path_steps(id, path_id, pos, page_id) VALUES ('s1', 'team', 0, 'p1'), ('s2', 'team', 1, 'p2'), ('s3', 'ws', 0, 'p1');
		INSERT INTO path_leads(path_id, user_id) VALUES ('team', 3), ('ws', 3), ('ws', 2);
		INSERT INTO path_people(path_id, user_id) VALUES ('team', 2), ('team', 3), ('ws', 2), ('ws', 3), ('x', 2);
		INSERT INTO path_reasons(path_id, user_id, group_id) VALUES ('team', 2, 1), ('team', 2, 2), ('team', 3, 0), ('ws', 2, 0), ('ws', 3, 1), ('x', 2, 0);
		INSERT INTO path_ticks(step_id, path_id, user_id, at) VALUES ('s1', 'team', 2, 1), ('s1', 'team', 3, 1), ('s3', 'ws', 2, 1), ('s3', 'ws', 3, 1)`)
	text("team:1 team:2 team:3 team:4 ws:1 ws:2 ws:3 x:2", `SELECT group_concat(x, ' ') FROM (SELECT path_id || ':' || user_id AS x FROM path_access ORDER BY 1)`)
	do(`DELETE FROM user_group_members WHERE group_id = 1 AND user_id = 2`)
	text("team:2 team:3 ws:2 ws:3 x:2", people)
	do(`DELETE FROM user_group_members WHERE group_id = 2 AND user_id = 2; INSERT INTO user_group_members(group_id, user_id) VALUES (2, 2)`)
	text("team:3 ws:2 ws:3 x:2", people)
	text("s1:3 s3:2 s3:3", ticks)
	do(`DELETE FROM workspace_members WHERE workspace_id = 1 AND user_id = 2; INSERT INTO workspace_members(workspace_id, user_id) VALUES (1, 2)`)
	text("team:3 ws:3 x:2", people)
	text("team:3 ws:3", leads)
	do(`INSERT INTO user_groups(id, name, created_at) VALUES (3, 'J', 1); INSERT INTO user_group_members(group_id, user_id) VALUES (3, 4);
		INSERT INTO path_people(path_id, user_id) VALUES ('team', 4); INSERT INTO path_reasons(path_id, user_id, group_id) VALUES ('team', 4, 3);
		DELETE FROM user_groups WHERE id = 3`)
	text("team:3 team:4 ws:3 x:2", people)
	do(`INSERT INTO notifications(user_id, actor_id, kind, ref, created_at) VALUES (4, 1, 'event', '{"w":"path","e":"team"}', 1), (4, 1, 'event', '{"w":"path","e":"x"}', 1), (4, 1, 'comment', 'c1', 1);
		DELETE FROM path_people WHERE user_id = 4`)
	text("0 1 1", `SELECT group_concat(read_at IS NULL, ' ') FROM (SELECT read_at FROM notifications WHERE user_id = 4 ORDER BY id)`)
	do(`DELETE FROM user_groups WHERE id = 1`)
	text("team:3 x:2", people)
	text("team:3", leads)
	do(`DELETE FROM workspace_members WHERE workspace_id = 1 AND user_id = 1`)
	text("team:1 ws:0 x:2", `SELECT group_concat(id || ':' || COALESCE(author_id, 0), ' ') FROM (SELECT * FROM paths ORDER BY id)`)
	do(`DELETE FROM pages WHERE id = 'p1'`)
	text("s1:- s2:p2 s3:-", `SELECT group_concat(id || ':' || COALESCE(page_id, '-'), ' ') FROM (SELECT * FROM path_steps ORDER BY id)`)
	do(`DELETE FROM allowed_emails WHERE email IN ('a@example.test', 'c@example.test'); INSERT INTO allowed_emails(email, added_at) VALUES ('c@example.test', 2)`)
	text("x:2", people)
	text("", leads)
	text("", ticks)
	text("team:0 ws:0 x:2", `SELECT group_concat(id || ':' || COALESCE(author_id, 0), ' ') FROM (SELECT * FROM paths ORDER BY id)`)
	do(`DELETE FROM users WHERE id = 2; DELETE FROM workspaces WHERE id = 1`)
	text("team x", `SELECT group_concat(id, ' ') FROM (SELECT * FROM paths ORDER BY id)`)
	text("", people)
	text("0", `SELECT count(*) FROM path_reasons`)
}

func TestPeopleStillLeaveReadingPathsAfterAllMigrations(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for name, table := range map[string]string{"path_left_team": "allowed_emails", "path_left_workspace": "workspace_members", "path_left_group": "user_group_members",
		"path_no_reason": "path_reasons", "path_off": "path_people", "path_no_day": "path_people", "path_shown_other": "path_steps", "path_group_gone": "user_groups", "path_access": "path_access"} {
		var on string
		if err := d.QueryRow(`SELECT tbl_name FROM sqlite_master WHERE type IN ('trigger', 'view') AND name = ?`, name).Scan(&on); err != nil || on != table {
			t.Errorf("%s is on %q, want %q: %v; a migration that rebuilds the table must create it again", name, on, table, err)
		}
	}
}
