package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV61AddsGoalsToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v60.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:60], ";\n") + `; PRAGMA user_version = 60;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1), (3, 'guest@example.test', 1);
		INSERT INTO allowed_emails(email, added_at) VALUES ('a@example.test', 1), ('b@example.test', 1);
		INSERT INTO workspaces(id, name, created_at) VALUES (1, 'W', 1);
		INSERT INTO workspace_members(workspace_id, user_id) VALUES (1, 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p', 1, 'P', 1, 1, 1);
		INSERT INTO page_guests(page_id, email, role, invited_by, created_at, expires_at) VALUES ('p', 'guest@example.test', 'view', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	text := func(want, query string) {
		t.Helper()
		var got string
		if err := d.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %s %v, want %s", query, got, err, want)
		}
	}
	if _, err := d.Exec(`INSERT INTO goals(id, workspace_id, title, quarter, owner_id, author_id, created_at) VALUES ('team', NULL, 'A', '2026-Q4', 2, 2, 1), ('ws', 1, 'B', '2026-Q4', 1, 1, 1);
		INSERT INTO goal_results(id, goal_id, title, start, target, bound, page_id, bound_by, value) VALUES ('r', 'team', 'R', 0, 1, 1, 'p', 2, 5), ('s', 'ws', 'S', 0, 1, 0, NULL, NULL, 5);
		INSERT INTO goal_points(result_id, day, value) VALUES ('r', '2026-12-28', 5), ('s', '2026-12-28', 5);
		INSERT INTO goal_checkins(goal_id, author_id, status, note, at) VALUES ('team', 2, 'on_track', '', 1), ('ws', 1, 'on_track', '', 1);
		INSERT INTO goal_reminders(user_id, wanted) VALUES (2, 1)`); err != nil {
		t.Fatal(err)
	}
	text("team:1 team:2 ws:1", `SELECT group_concat(x, ' ') FROM (SELECT goal_id || ':' || user_id AS x FROM goal_access ORDER BY 1)`)
	if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p'; DELETE FROM workspaces WHERE id = 1; DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	text("1", `SELECT count(*) FROM goals WHERE id = 'team' AND owner_id IS NULL AND author_id IS NULL`)
	text("1", `SELECT count(*) FROM goal_results WHERE id = 'r' AND bound = 1 AND page_id IS NULL AND bound_by IS NULL`)
	text("0", `SELECT (SELECT count(*) FROM goals WHERE id = 'ws') + (SELECT count(*) FROM goal_results WHERE id = 's') + (SELECT count(*) FROM goal_points WHERE result_id = 's')
		+ (SELECT count(*) FROM goal_checkins WHERE goal_id = 'ws') + (SELECT count(*) FROM goal_reminders)`)
	text("1", `SELECT count(*) FROM goal_checkins WHERE author_id IS NULL`)
}
