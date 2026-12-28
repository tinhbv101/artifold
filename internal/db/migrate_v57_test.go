package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV57AddsTeamEventsToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v56.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:56], ";\n") + `; PRAGMA user_version = 56;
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
	if _, err := d.Exec(`INSERT INTO team_events(id, workspace_id, private, title, page_id, author_id, zone, start_at, end_at, last_day, seen_from, seen_to, updated_at) VALUES
			('team', NULL, 0, 'A', 'p', 2, 'UTC', 1, 2, '1970-01-01', 1, 2, 1), ('ws', 1, 0, 'B', NULL, 1, 'UTC', 1, 2, '1970-01-01', 1, 2, 1),
			('own', NULL, 1, 'C', NULL, 1, 'UTC', 1, 2, '1970-01-01', 1, 2, 1), ('invited', NULL, 1, 'D', NULL, 1, 'UTC', 1, 2, '1970-01-01', 1, 2, 1);
		INSERT INTO team_event_people(event_id, user_id) VALUES ('invited', 2), ('invited', 3), ('ws', 2);
		INSERT INTO team_event_changes(event_id, day) VALUES ('ws', '1970-01-01')`); err != nil {
		t.Fatal(err)
	}
	text("invited:1 invited:2 own:1 team:1 team:2 ws:1", `SELECT group_concat(x, ' ') FROM (SELECT event_id || ':' || user_id AS x FROM team_event_access ORDER BY 1)`)
	if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p'; DELETE FROM workspaces WHERE id = 1; DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	text("1", `SELECT count(*) FROM team_events WHERE id = 'team' AND page_id IS NULL AND author_id IS NULL`)
	text("0", `SELECT (SELECT count(*) FROM team_events WHERE id = 'ws') + (SELECT count(*) FROM team_event_changes)`)
	text("invited:3", `SELECT group_concat(event_id || ':' || user_id) FROM team_event_people`)
}

func TestInvitationsAreStillCleanedUpAfterAllMigrations(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "new.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for name, table := range map[string]string{"team_event_left_team": "allowed_emails", "team_event_left_workspace": "workspace_members",
		"team_event_left_group": "user_group_members", "team_event_access": "team_event_access"} {
		var on string
		if err := d.QueryRow(`SELECT tbl_name FROM sqlite_master WHERE type IN ('trigger', 'view') AND name = ?`, name).Scan(&on); err != nil || on != table {
			t.Errorf("%s is on %q, want %q: %v; a migration that rebuilds the table must create it again", name, on, table, err)
		}
	}
}
