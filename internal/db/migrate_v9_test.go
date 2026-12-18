package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV9KeepsData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v9.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:9], ";\n") + "; PRAGMA user_version = 9"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1)`,
		`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 'Trang', 1, 1, 1)`,
		`INSERT INTO page_links(page_id, token, created_at) VALUES ('p1', 'tok', 1)`,
		`INSERT INTO page_comments(page_id, user_id, body, created_at) VALUES ('p1', 2, 'chào', 1)`,
		`INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at) VALUES (1, 'comment', 'p1', 2, 'c1', 1)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	d.Close()

	d, err = Open(path)
	if err != nil {
		t.Fatalf("Open v9: %v", err)
	}
	defer d.Close()
	var v, notes, comments int
	var tok string
	var gen int64
	if err := d.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != schemaVersion {
		t.Fatalf("version = %d, %v", v, err)
	}
	if err := d.QueryRow(`SELECT token, gen FROM page_links WHERE page_id = 'p1'`).Scan(&tok, &gen); err != nil || tok != "tok" || gen != 0 {
		t.Errorf("link = %q %d, %v", tok, gen, err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM notifications WHERE actor_id = 2`).Scan(&notes); err != nil || notes != 1 {
		t.Errorf("notifications = %d, %v", notes, err)
	}
	if err := d.QueryRow(`SELECT count(*) FROM page_comments`).Scan(&comments); err != nil || comments != 1 {
		t.Errorf("comments = %d, %v", comments, err)
	}
	for _, q := range []string{
		`INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at) VALUES (1, 'comment', 'p1', 0, 'g1', 2)`,
		`INSERT INTO page_link_saved(page_id, guest_comments) VALUES ('p1', 1)`,
		`INSERT INTO folders(name, created_by, created_at) VALUES ('F', 1, 1)`,
		`INSERT INTO audit_log(at, actor_id, action, page_id, details) VALUES (1, 1, 'create', 'p1', '{}')`,
		`INSERT INTO team_channels(kind, name, secret, hint, created_at) VALUES ('slack', 'x', x'00', '1234', 1)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Errorf("%s: %v", q, err)
		}
	}
	var fk string
	if err := d.QueryRow(`PRAGMA foreign_key_check`).Scan(&fk); err != sql.ErrNoRows {
		t.Errorf("foreign key violations after migrating: %v %s", err, fk)
	}
}
