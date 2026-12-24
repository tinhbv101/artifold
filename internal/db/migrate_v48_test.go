package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV47AddsFormFiles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v47.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:47], ";\n") + `; PRAGMA user_version = 47;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 't', 1, 0, 0)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO form_files(id, form_id, field_id, uploader_id, name, size, content_type, created_at) VALUES ('a', 'p1', 'q', 1, 'n', 1, 'text/plain', 1);
		DELETE FROM pages WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.QueryRow(`SELECT count(*) FROM form_files`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left after the form is gone, %v", left, err)
	}
}
