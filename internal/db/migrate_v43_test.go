package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV42AddsFormApprovals(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v42.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:42], ";\n") + `; PRAGMA user_version = 42;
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
	if _, err := d.Exec(`INSERT INTO form_requests(id, form_id, title, submitter_id, answers, status, step, created_at) VALUES (1, 'p1', 't', 1, '[]', 'running', 1, 1);
		INSERT INTO form_request_steps(request_id, step, name, mode, allow_self) VALUES (1, 1, '', 'any', 0);
		INSERT INTO form_request_approvers(request_id, step, user_id) VALUES (1, 1, 1);
		DELETE FROM pages WHERE id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := d.QueryRow(`SELECT (SELECT count(*) FROM form_requests) + (SELECT count(*) FROM form_request_steps) + (SELECT count(*) FROM form_request_approvers)`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left after the form is gone, %v", left, err)
	}
}
