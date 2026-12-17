package db

import (
	"database/sql"
	"path/filepath"
	"testing"
)

func TestOpen_CreatesSchema(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.db")
	d, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	for _, table := range []string{"allowed_emails", "users", "sessions", "api_keys", "pages", "page_shares", "page_versions",
		"page_links", "page_pins", "page_comments", "mobile_codes", "notifications", "push_devices", "live_snapshots"} {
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
	if err := d2.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != schemaVersion {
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

	mustExec(`INSERT INTO page_links(page_id, token, created_at) VALUES ('p1', 'tok', 1)`)
	mustExec(`INSERT INTO page_pins(user_id, page_id, created_at) VALUES (1, 'p1', 1)`)
	mustExec(`INSERT INTO page_comments(page_id, user_id, body, created_at) VALUES ('p1', 1, 'hi', 1)`)
	mustExec(`DELETE FROM pages WHERE id = 'p1'`)
	var n int
	if err := d.QueryRow(`SELECT (SELECT count(*) FROM page_versions) + (SELECT count(*) FROM page_shares) +
		(SELECT count(*) FROM page_links) + (SELECT count(*) FROM page_pins) + (SELECT count(*) FROM page_comments)`).Scan(&n); err != nil || n != 0 {
		t.Errorf("cascade left %d rows, err = %v", n, err)
	}
}

// A database created by the first release must gain the later tables on open.
func TestOpen_MigratesV1(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(schema + `; PRAGMA user_version = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d2.Close()
	var n, ver int
	if err := d2.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name IN ('page_links', 'page_pins', 'page_comments')`).Scan(&n); err != nil || n != 3 {
		t.Errorf("new tables = %d, err = %v", n, err)
	}
	if err := d2.QueryRow(`SELECT count(*) FROM users`).Scan(&n); err != nil || n != 1 {
		t.Errorf("users lost: %d %v", n, err)
	}
	if err := d2.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != schemaVersion {
		t.Errorf("user_version = %d, err = %v", ver, err)
	}
}

func TestMigrateToV4(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v3.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(schema + ";" + migrate2 + ";" + migrate3 + `; PRAGMA user_version = 3`); err != nil {
		t.Fatal(err)
	}
	d.Close()

	d2, err := Open(path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d2.Close()
	for _, q := range []string{
		`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1)`,
		`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 't', 1, 1, 1)`,
		`INSERT INTO notion_connections(user_id, token_enc, workspace_name, created_at) VALUES (1, x'00', 'ws', 1)`,
		`INSERT INTO page_data_sources(page_id, name, data_source_id, title, created_at) VALUES ('p1', 'tasks', 'abc', 'Tasks', 1)`,
	} {
		if _, err := d2.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var props string
	if err := d2.QueryRow(`SELECT properties FROM page_data_sources`).Scan(&props); err != nil || props != "[]" {
		t.Errorf("properties = %q, err = %v", props, err)
	}
	var ver int
	if err := d2.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != schemaVersion {
		t.Errorf("user_version = %d, err = %v", ver, err)
	}
}

func TestMigrate5(t *testing.T) {
	check := func(t *testing.T, d *sql.DB) {
		t.Helper()
		for _, q := range []string{
			`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1)`,
			`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 't', 1, 1, 1)`,
			`INSERT INTO live_stores(page_id, seq, bytes, records) VALUES ('p1', 1, 10, 1)`,
			`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES ('p1', 'board', 'e1', '{}', 1, 1, 1)`,
		} {
			if _, err := d.Exec(q); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
		var kind string
		var deleted int
		if err := d.QueryRow(`SELECT live_kind FROM pages`).Scan(&kind); err != nil || kind != "" {
			t.Errorf("live_kind = %q, err = %v", kind, err)
		}
		if err := d.QueryRow(`SELECT deleted FROM live_records`).Scan(&deleted); err != nil || deleted != 0 {
			t.Errorf("deleted = %d, err = %v", deleted, err)
		}
		var purged int
		if err := d.QueryRow(`SELECT purged_seq FROM live_stores`).Scan(&purged); err != nil || purged != 0 {
			t.Errorf("purged_seq = %d, err = %v", purged, err)
		}
		var n int
		if err := d.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name='live_records_seq'`).Scan(&n); err != nil || n != 1 {
			t.Errorf("index = %d, err = %v", n, err)
		}
		if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p1'`); err != nil {
			t.Fatal(err)
		}
		if err := d.QueryRow(`SELECT (SELECT count(*) FROM live_stores) + (SELECT count(*) FROM live_records)`).Scan(&n); err != nil || n != 0 {
			t.Errorf("cascade left %d rows, err = %v", n, err)
		}
	}
	t.Run("fresh", func(t *testing.T) {
		d, err := Open(filepath.Join(t.TempDir(), "a.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		check(t, d)
	})
	t.Run("from v4", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "v4.db")
		d, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(schema + ";" + migrate2 + ";" + migrate3 + ";" + migrate4 + `; PRAGMA user_version = 4`); err != nil {
			t.Fatal(err)
		}
		d.Close()
		d2, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer d2.Close()
		var ver int
		if err := d2.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != schemaVersion {
			t.Errorf("user_version = %d, err = %v", ver, err)
		}
		check(t, d2)
	})
}

func TestMigrate6(t *testing.T) {
	check := func(t *testing.T, d *sql.DB) {
		t.Helper()
		if _, err := d.Exec(`INSERT INTO page_search(page_id, title, body) VALUES ('p1', 'Hồi sức', 'khám buồng')`); err != nil {
			t.Fatal(err)
		}
		var id string
		if err := d.QueryRow(`SELECT page_id FROM page_search WHERE page_search MATCH '"kham"* AND "buong"*'`).Scan(&id); err != nil || id != "p1" {
			t.Errorf("match = %q, err = %v", id, err)
		}
	}
	t.Run("fresh", func(t *testing.T) {
		d, err := Open(filepath.Join(t.TempDir(), "a.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		check(t, d)
	})
	t.Run("from v5", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "v5.db")
		d, err := sql.Open("sqlite", path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(schema + ";" + migrate2 + ";" + migrate3 + ";" + migrate4 + ";" + migrate5 + `; PRAGMA user_version = 5`); err != nil {
			t.Fatal(err)
		}
		d.Close()
		d2, err := Open(path)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer d2.Close()
		var ver int
		if err := d2.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil || ver != schemaVersion {
			t.Errorf("user_version = %d, err = %v", ver, err)
		}
		check(t, d2)
	})
}
