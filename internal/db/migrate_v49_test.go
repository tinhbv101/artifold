package db

import (
	"path/filepath"
	"testing"
)

func TestV49WeeklyHours(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if _, err := d.Exec(`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1);
		INSERT INTO weekly_hours(user_id, hours) VALUES (1, 0), (2, 37.5)`); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{"-1", "168.25"} {
		if _, err := d.Exec(`UPDATE weekly_hours SET hours = ` + h); err == nil {
			t.Errorf("%s hours accepted", h)
		}
	}
	var n int
	if _, err := d.Exec(`DELETE FROM users WHERE id = 1`); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM weekly_hours`).Scan(&n); err != nil || n != 1 {
		t.Errorf("rows after a user is deleted = %d %v", n, err)
	}
}
