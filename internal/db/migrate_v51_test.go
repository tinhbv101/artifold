package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV51LeavesEveryPageUnlocked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v50.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:50], ";\n") + `; PRAGMA user_version = 50;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1);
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
	one(1, `SELECT count(*) FROM pages WHERE locked_at IS NULL AND locked_by IS NULL AND editors_lock = 0`)
	if _, err := d.Exec(`UPDATE pages SET locked_at = 5, locked_by = 2; DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	one(1, `SELECT count(*) FROM pages WHERE locked_at = 5 AND locked_by IS NULL`)
}
