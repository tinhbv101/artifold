package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV50KeepsSessionsAndLinksPushDevices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v49.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:49], ";\n") + `; PRAGMA user_version = 49;
		INSERT INTO users(id, email, created_at, last_login_at) VALUES (1, 'a@example.test', 1, 5), (2, 'b@example.test', 1, NULL);
		INSERT INTO passkeys(id, user_id, credential_id, credential, name, created_at) VALUES (4, 1, x'01', '{}', 'k', 1);
		INSERT INTO sessions(token_hash, user_id, expires_at, created_at, passkey_id) VALUES ('old', 1, 99, 5, NULL), ('pk', 1, 98, 6, 4);
		INSERT INTO push_devices(user_id, platform, token, created_at, last_seen_at) VALUES (1, 'fcm', 'before', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	one := func(want, query string) {
		t.Helper()
		var got sql.NullString
		if err := d.QueryRow(query).Scan(&got); err != nil || got.String != want {
			t.Errorf("%s = %q %v, want %q", query, got.String, err, want)
		}
	}
	one("old 1 99 5||||", `SELECT token_hash || ' ' || user_id || ' ' || expires_at || ' ' || created_at || '|' || method || '|' || client || '|' || system || '|' || network
		FROM sessions WHERE token_hash = 'old' AND last_used_at IS NULL AND device_id IS NULL`)
	one("4", `SELECT passkey_id FROM sessions WHERE token_hash = 'pk'`)
	one("1", `SELECT count(*) FROM push_devices WHERE session_id IS NULL`)
	one("1,0", `SELECT group_concat(signed_in) FROM (SELECT signed_in FROM users ORDER BY id)`)

	if _, err := d.Exec(`UPDATE push_devices SET session_id = (SELECT id FROM sessions WHERE token_hash = 'pk'); DELETE FROM passkeys`); err != nil {
		t.Fatal(err)
	}
	one("old", `SELECT group_concat(token_hash) FROM sessions`)
	one("0", `SELECT count(*) FROM push_devices`)

	if _, err := d.Exec(`INSERT INTO sessions(token_hash, user_id, expires_at, created_at) VALUES ('x', 1, 9, 9)`); err != nil {
		t.Fatal(err)
	}
	var first, second int64
	last := func(id *int64) {
		t.Helper()
		if err := d.QueryRow(`SELECT max(id) FROM sessions`).Scan(id); err != nil {
			t.Fatal(err)
		}
	}
	last(&first)
	if _, err := d.Exec(`DELETE FROM sessions; INSERT INTO sessions(token_hash, user_id, expires_at, created_at) VALUES ('y', 1, 9, 9)`); err != nil {
		t.Fatal(err)
	}
	if last(&second); second <= first {
		t.Errorf("session id %d is used again after %d", second, first)
	}
	if _, err := d.Exec(`INSERT INTO known_devices(id, user_id, token_hash, last_seen_at) VALUES (1, 1, 'd', 1); UPDATE sessions SET device_id = 1; DELETE FROM known_devices`); err != nil {
		t.Fatal(err)
	}
	one("1", `SELECT count(*) FROM sessions WHERE device_id IS NULL`)
}
