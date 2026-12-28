package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV58AddsTimeOffToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v57.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:57], ";\n") + `; PRAGMA user_version = 57;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1);
		INSERT INTO weekly_hours(user_id, hours) VALUES (1, 32)`); err != nil {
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
	text("id user_id from_day to_day part", `SELECT group_concat(name, ' ') FROM pragma_table_info('time_off')`)
	if _, err := d.Exec(`INSERT INTO time_off(user_id, from_day, to_day, part) VALUES (1, '2026-12-28', '2026-12-30', 3), (2, '2026-12-28', '2026-12-28', 1);
		INSERT INTO team_holidays(from_day, to_day, name) VALUES ('2027-01-01', '2027-01-01', 'Tết dương lịch')`); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`(1, '2026-12-28', '2026-12-30', 3)`, `(1, '2026-12-30', '2026-12-28', 3)`, `(1, '2026-12-28', '2026-12-28', 0)`, `(1, '2026-12-28', '2026-12-28', 4)`} {
		if _, err := d.Exec(`INSERT INTO time_off(user_id, from_day, to_day, part) VALUES ` + bad); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if _, err := d.Exec(`DELETE FROM users WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	text("2", `SELECT group_concat(user_id) FROM time_off`)
	text("1", `SELECT count(*) FROM team_holidays`)
}
