package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV55AddsTheGlossaryToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v54.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:54], ";\n") + `; PRAGMA user_version = 54;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1);
		INSERT INTO workspaces(id, name, created_at) VALUES (1, 'W', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p', 1, 'P', 1, 1, 1)`); err != nil {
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
	one(2, `SELECT count(*) FROM users WHERE glossary_off = 0`)
	if _, err := d.Exec(`INSERT INTO glossary_terms(workspace_id, term, meaning, page_id, author_id, updated_at)
		VALUES (NULL, 'A', 'a', 'p', 2, 1), (1, 'B', 'b', NULL, 1, 1);
		DELETE FROM pages WHERE id = 'p'; DELETE FROM users WHERE id = 2; DELETE FROM workspaces WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	one(1, `SELECT count(*) FROM glossary_terms WHERE term = 'A' AND page_id IS NULL AND author_id IS NULL AND spellings = '[]'`)
	one(0, `SELECT count(*) FROM glossary_terms WHERE term = 'B'`)
}
