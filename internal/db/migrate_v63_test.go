package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV63AddsTheDecisionIndexToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v62.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:62], ";\n") + `; PRAGMA user_version = 62;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('p', 1, 'P', 1, 1, 1, 'doc');
		INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES ('p', 'blocks', 'b1', '{"at":"a0","type":"quote"}', 1, 1, 1, 0)`); err != nil {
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
	rows := `SELECT (SELECT count(*) FROM doc_decisions) + (SELECT count(*) FROM doc_decision_pages)`
	one(1, `SELECT count(*) FROM live_records WHERE id = 'b1'`)
	one(0, rows)
	if _, err := d.Exec(`INSERT INTO doc_decisions(page_id, block_id, text, folded, who, status, changed_at) VALUES ('p', 'b1', 'x', 'x', 404, 'decided', 1);
		INSERT INTO doc_decision_pages(page_id) VALUES ('p'); DELETE FROM pages WHERE id = 'p'`); err != nil {
		t.Fatal(err)
	}
	one(0, rows)
}
