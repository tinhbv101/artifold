package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV60AddsTheTimeLogToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v59.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:59], ";\n") + `; PRAGMA user_version = 59;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p', 1, 'P', 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	text := func(want, query string) {
		t.Helper()
		var got string
		if err := d.QueryRow(query).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %s %v, want %s", query, got, err, want)
		}
	}
	if _, err := d.Exec(`INSERT INTO time_log(id, user_id, page_id, card_id, day, hours, note, created_at) VALUES ('a', 1, 'p', 'k', '2027-01-01', 25, '', 1), ('b', 2, 'p', 'k', '2027-01-01', 2400, '', 1);
		INSERT INTO time_clocks(user_id, id, page_id, card_id, started_at) VALUES (1, 'x', 'p', 'k', 1), (2, 'y', 'p', 'k', 1)`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		`INSERT INTO time_log(id, user_id, page_id, card_id, day, hours, created_at) VALUES ('c', 1, 'p', 'k', '2027-01-01', 24, 1)`,
		`INSERT INTO time_log(id, user_id, page_id, card_id, day, hours, created_at) VALUES ('c', 1, 'p', 'k', '2027-01-01', 2401, 1)`,
		`INSERT INTO time_clocks(user_id, id, page_id, card_id, started_at) VALUES (1, 'z', 'p', 'k', 1)`,
	} {
		if _, err := d.Exec(bad); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p'`); err != nil {
		t.Fatal(err)
	}
	text("2", `SELECT count(*) FROM time_log WHERE page_id IS NULL`)
	text("2", `SELECT count(*) FROM time_clocks WHERE page_id IS NULL`)
	if _, err := d.Exec(`DELETE FROM users WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	text("b", `SELECT group_concat(id) FROM time_log`)
	text("y", `SELECT group_concat(id) FROM time_clocks`)
}
