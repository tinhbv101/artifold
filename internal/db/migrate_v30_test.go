package db

import (
	"database/sql"
	"maps"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV30GivesOldKeysFullScope(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v30.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:30], ";\n") + "; PRAGMA user_version = 30"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1)`,
		`INSERT INTO api_keys(user_id, name, prefix, key_hash, created_at) VALUES (1, 'old', 'aaaa1111', 'h1', 1)`,
		`INSERT INTO api_keys(user_id, name, prefix, key_hash, created_at, scope) VALUES (1, 'ext', 'bbbb2222', 'h2', 1, 'clips')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	d.Close()

	d, err = Open(path)
	if err != nil {
		t.Fatalf("Open v30: %v", err)
	}
	defer d.Close()
	rows, err := d.Query(`SELECT name, scope FROM api_keys ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var name, scope string
		if err := rows.Scan(&name, &scope); err != nil {
			t.Fatal(err)
		}
		got = append(got, name+"="+scope)
	}
	if strings.Join(got, ",") != "old=full,ext=clips" {
		t.Fatalf("scopes = %v", got)
	}
}

func schemaOf(t *testing.T, d *sql.DB) map[string]string {
	t.Helper()
	rows, err := d.Query(`SELECT type || ' ' || name, COALESCE(sql, '') FROM sqlite_master`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var name, stmt string
		if err := rows.Scan(&name, &stmt); err != nil {
			t.Fatal(err)
		}
		out[name] = strings.Join(strings.Fields(strings.ReplaceAll(stmt, `"`, "")), " ")
	}
	return out
}

func TestMigrateFromV30KeepsSnapshotsAndMatchesAFreshDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v30.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		strings.Join(migrations[:30], ";\n") + "; PRAGMA user_version = 30",
		`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1)`,
		`INSERT INTO pages(id, title, owner_id, current_version, live_kind, created_at, updated_at) VALUES ('p1', 'Trang', 1, 1, 'doc', 1, 1)`,
		`INSERT INTO live_snapshots(id, page_id, kind, seq, author_id, author_name, reason, records, bytes, data, created_at)
			VALUES (7, 'p1', 'doc', 3, 1, 'Ăn', 'batch', 2, 3, x'00ff10', 5)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%.80s: %v", q, err)
		}
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	var row string
	if err := d.QueryRow(`SELECT id || page_id || kind || seq || author_name || reason || records || bytes || hex(data) || created_at FROM live_snapshots`).Scan(&row); err != nil || row != "7p1doc3Ănbatch2300FF105" {
		t.Errorf("snapshot = %q %v", row, err)
	}
	if err := d.QueryRow(`SELECT "table" FROM pragma_foreign_key_check`).Scan(&row); err != sql.ErrNoRows {
		t.Errorf("foreign key check: %q %v", row, err)
	}
	fresh, err := Open(filepath.Join(t.TempDir(), "fresh.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if got, want := schemaOf(t, d), schemaOf(t, fresh); !maps.Equal(got, want) {
		t.Errorf("schema differs from a fresh database: %d and %d objects", len(got), len(want))
	}
}
