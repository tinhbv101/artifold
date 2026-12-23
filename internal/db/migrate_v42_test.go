package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV41KeepsNotificationsAndAllowsPageless(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v41.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:41], ";\n") + `; PRAGMA user_version = 41;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1);
		INSERT INTO sessions(token_hash, user_id, expires_at, created_at) VALUES ('s', 1, 9, 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 't', 1, 0, 0);
		INSERT INTO notifications(id, user_id, kind, page_id, actor_id, ref, created_at, read_at, snoozed_until) VALUES (7, 1, 'mention', 'p1', 1, 'c3', 10, 11, 12)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var id, created, read, snoozed int64
	var page, ref string
	if err := d.QueryRow(`SELECT id, page_id, ref, created_at, read_at, snoozed_until FROM notifications`).Scan(&id, &page, &ref, &created, &read, &snoozed); err != nil {
		t.Fatal(err)
	}
	if id != 7 || page != "p1" || ref != "c3" || created != 10 || read != 11 || snoozed != 12 {
		t.Fatalf("note = %d %s %s %d %d %d", id, page, ref, created, read, snoozed)
	}
	if _, err := d.Exec(`INSERT INTO notifications(user_id, kind, page_id, actor_id, created_at) VALUES (1, 'passkey', NULL, 1, 1)`); err != nil {
		t.Fatalf("note without a page: %v", err)
	}
	if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO passkeys(id, user_id, credential_id, credential, name, created_at) VALUES (1, 1, x'01', '{}', 'k', 1);
		INSERT INTO sessions(token_hash, user_id, expires_at, created_at, passkey_id) VALUES ('p', 1, 9, 1, 1);
		DELETE FROM passkeys WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	var sessions string
	if err := d.QueryRow(`SELECT group_concat(token_hash) FROM sessions`).Scan(&sessions); err != nil || sessions != "s" {
		t.Errorf("sessions after the passkey is gone = %q %v", sessions, err)
	}
	var left int
	if err := d.QueryRow(`SELECT count(*) FROM notifications`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("after the page is gone: %d notes, %v", left, err)
	}
}
