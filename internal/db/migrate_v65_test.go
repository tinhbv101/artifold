package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV65AddsQuizzesToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v64.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:64], ";\n") + `; PRAGMA user_version = 64;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('p', 1, 'P', 1, 1, 1, 'form')`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	count := func(want int, table string) {
		t.Helper()
		var got int
		if err := d.QueryRow(`SELECT count(*) FROM ` + table).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %d %v, want %d", table, got, err, want)
		}
	}
	if _, err := d.Exec(`INSERT INTO form_quizzes(form_id, pass, reveal, answers) VALUES ('p', 80, 'pass', '[]');
		INSERT INTO form_quiz_results(form_id, user_id, created_at, given, marks, status, score, max, key_rev) VALUES
			('p', 1, 1, '{}', '{}', 'passed', 1, 1, 1), ('p', 2, 1, '{}', '{}', 'failed', 0, 1, 1), ('p', NULL, 1, '{}', '{}', 'failed', 0, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	send := func(user any, id string) error {
		_, err := d.Exec(`INSERT INTO form_quiz_results(form_id, user_id, created_at, given, marks, status, score, max, key_rev, sent_id) VALUES ('p', ?, 1, '{}', '{}', 'failed', 0, 1, 1, ?)`, user, id)
		return err
	}
	for _, user := range []any{2, nil} {
		if err := send(user, "x"); err != nil {
			t.Fatal(err)
		}
		if send(user, "x") == nil {
			t.Errorf("the same answer of %v was stored twice", user)
		}
	}
	if _, err := d.Exec(`DELETE FROM form_quiz_results WHERE sent_id <> ''`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	count(2, "form_quiz_results")
	if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p'`); err != nil {
		t.Fatal(err)
	}
	count(0, "form_quiz_results")
	count(0, "form_quizzes")
}
