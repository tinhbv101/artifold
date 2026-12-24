package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV45AddsReviewDaysThatGoWithTheirPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v45.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:45], ";\n") + `; PRAGMA user_version = 45;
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
	if _, err := d.Exec(`INSERT INTO page_freshness(page_id, person_id, months, due_day) VALUES ('p1', 1, 3, '2026-01-31')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.QueryRow(`SELECT count(*) FROM page_freshness`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left after the page is gone, %v", left, err)
	}
}
