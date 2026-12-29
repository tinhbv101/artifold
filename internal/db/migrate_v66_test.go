package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV66AddsSentResponsesToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v65.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:65], ";\n") + `; PRAGMA user_version = 65;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('p', 1, 'P', 1, 1, 1, 'form');
		INSERT INTO form_requests(id, form_id, title, submitter_id, answers, status, step, created_at) VALUES (7, 'p', 'P', 1, '[]', 'running', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	exec := func(q string) {
		t.Helper()
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	count := func(want int) {
		t.Helper()
		var got int
		if err := d.QueryRow(`SELECT count(*) FROM form_sent`).Scan(&got); err != nil || got != want {
			t.Errorf("form_sent = %d %v, want %d", got, err, want)
		}
	}
	exec(`INSERT INTO form_sent(form_id, user_id, sent_id, sent_sum, request_id, sent_at) VALUES ('p', 1, 'x', '', 7, 1), ('p', 0, 'x', '', NULL, 1)`)
	if _, err := d.Exec(`INSERT INTO form_sent(form_id, user_id, sent_id, sent_sum, sent_at) VALUES ('p', 0, 'x', '', 2)`); err == nil {
		t.Error("the same response was noted twice")
	}
	exec(`DELETE FROM form_requests`)
	count(1)
	exec(`DELETE FROM pages`)
	count(0)
}
