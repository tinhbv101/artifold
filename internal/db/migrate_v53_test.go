package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV53AddsTheTaskIndexToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v52.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:52], ";\n") + `; PRAGMA user_version = 52;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('p', 1, 'P', 1, 1, 1, 'doc');
		INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES ('p', 'blocks', 'b1', '{"at":"a0","type":"check"}', 1, 1, 1, 0)`); err != nil {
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
	one(1, `SELECT count(*) FROM live_records WHERE id = 'b1'`)
	one(0, `SELECT (SELECT count(*) FROM doc_tasks) + (SELECT count(*) FROM doc_task_pages)`)
	if _, err := d.Exec(`INSERT INTO doc_tasks(page_id, block_id, text, who, changed_at) VALUES ('p', 'b1', 'x', 404, 1); INSERT INTO doc_task_pages VALUES ('p');
		DELETE FROM pages WHERE id = 'p'`); err != nil {
		t.Fatal(err)
	}
	one(0, `SELECT (SELECT count(*) FROM doc_tasks) + (SELECT count(*) FROM doc_task_pages)`)
}
