package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV52AddsRemindersToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v51.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:51], ";\n") + `; PRAGMA user_version = 51;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, locked_at) VALUES ('p', 1, 'P', 1, 1, 1, 5), ('q', 1, 'Q', 1, 1, 1, NULL);
		INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at) VALUES (2, 'comment', 'p', 1, 'c1', 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	one := func(want int, query string) {
		t.Helper()
		var got int
		if err := d.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %d %v, want %d", query, got, err, want)
		}
	}
	one(1, `SELECT count(*) FROM pages WHERE id = 'p' AND title = 'P' AND locked_at = 5`)
	one(1, `SELECT count(*) FROM notifications WHERE user_id = 2 AND ref = 'c1'`)
	one(0, `SELECT count(*) FROM reminders`)
	if _, err := d.Exec(`INSERT INTO reminders(user_id, page_id, due_at, created_at) VALUES (1, 'p', 9, 1), (2, 'p', 9, 1), (2, 'q', 9, 1);
		DELETE FROM pages WHERE id = 'q'`); err != nil {
		t.Fatal(err)
	}
	one(2, `SELECT count(*) FROM reminders WHERE ref = '' AND note = ''`)
	if _, err := d.Exec(`DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	one(1, `SELECT count(*) FROM reminders`)
}
