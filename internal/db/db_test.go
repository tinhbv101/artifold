package db

import (
	"path/filepath"
	"testing"
)

func TestOpen_CreatesSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, table := range []string{"allowed_emails", "users", "sessions", "api_keys", "pages", "page_shares", "page_versions"} {
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s: n=%d err=%v", table, n, err)
		}
	}
	var mode string
	if err := d.QueryRow(`PRAGMA journal_mode`).Scan(&mode); err != nil || mode != "wal" {
		t.Errorf("journal_mode = %q, err = %v", mode, err)
	}
	var fk int
	if err := d.QueryRow(`PRAGMA foreign_keys`).Scan(&fk); err != nil || fk != 1 {
		t.Errorf("foreign_keys = %d, err = %v", fk, err)
	}
	if _, err := d.Exec(`INSERT INTO allowed_emails(email, added_at) VALUES ('a@example.test', 1)`); err != nil {
		t.Fatalf("insert: %v", err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer d2.Close()
	var n, ver int
	if err := d2.QueryRow(`SELECT count(*) FROM allowed_emails`).Scan(&n); err != nil || n != 1 {
		t.Errorf("row lost on reopen: n=%d err=%v", n, err)
	}
	if err := d2.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != 1 {
		t.Errorf("user_version = %d, err = %v", ver, err)
	}
}

func TestSchema_Constraints(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	mustExec(`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1)`)
	mustExec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 't', 1, 1, 1)`)
	mustExec(`INSERT INTO page_versions(page_id, version, created_by, created_at, size_bytes) VALUES ('p1', 1, 1, 1, 10)`)
	mustExec(`INSERT INTO page_shares(page_id, email, role) VALUES ('p1', 'b@example.test', 'view')`)
	mustExec(`INSERT INTO api_keys(user_id, name, prefix, key_hash, created_at) VALUES (1, 'k', 'abcd1234', 'h', 1)`)

	rejects := []struct {
		name string
		q    string
	}{
		{"duplicate version", `INSERT INTO page_versions(page_id, version, created_by, created_at, size_bytes) VALUES ('p1', 1, 1, 2, 10)`},
		{"duplicate key prefix", `INSERT INTO api_keys(user_id, name, prefix, key_hash, created_at) VALUES (1, 'k2', 'abcd1234', 'h2', 1)`},
		{"bad team_access", `UPDATE pages SET team_access = 'owner' WHERE id = 'p1'`},
		{"bad share role", `INSERT INTO page_shares(page_id, email, role) VALUES ('p1', 'c@example.test', 'admin')`},
		{"share on missing page", `INSERT INTO page_shares(page_id, email, role) VALUES ('nope', 'c@example.test', 'view')`},
	}
	for _, r := range rejects {
		if _, err := d.Exec(r.q); err == nil {
			t.Errorf("%s: expected constraint error", r.name)
		}
	}
	for _, v := range []string{"view", "edit"} {
		mustExec(`UPDATE pages SET team_access = ? WHERE id = 'p1'`, v)
	}
	mustExec(`UPDATE pages SET team_access = NULL WHERE id = 'p1'`)

	mustExec(`DELETE FROM pages WHERE id = 'p1'`)
	var n int
	if err := d.QueryRow(`SELECT (SELECT count(*) FROM page_versions) + (SELECT count(*) FROM page_shares)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("cascade left %d rows, err = %v", n, err)
	}
}
