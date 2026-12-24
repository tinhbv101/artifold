package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV44AddsReadRoundsThatGoWithTheirPage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v44.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:44], ";\n") + `; PRAGMA user_version = 44;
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
	const round = `INSERT INTO read_rounds(id, page_id, round, asker_id, version, seq, created_at) VALUES (%, 'p1', 1, 1, 1, 0, 1)`
	if _, err := d.Exec(strings.Replace(round, "%", "1", 1) + `; INSERT INTO read_recipients(round_id, user_id) VALUES (1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Replace(round, "%", "2", 1)); err == nil {
		t.Error("a page has the same round twice")
	}
	if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.QueryRow(`SELECT (SELECT count(*) FROM read_rounds) + (SELECT count(*) FROM read_recipients)`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left after the page is gone, %v", left, err)
	}
}
