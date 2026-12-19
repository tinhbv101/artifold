package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV14KeepsNotificationsAndTheirKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v14.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:14], ";\n") + "; PRAGMA user_version = 14"); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1)`,
		`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 'Trang', 1, 1, 1), ('p2', 1, 'Khác', 1, 1, 1)`,
		`INSERT INTO page_shares(page_id, email, role) VALUES ('p1', 'b@example.test', 'view')`,
		`INSERT INTO page_comments(page_id, user_id, body, created_at) VALUES ('p1', 2, 'chào', 1)`,
		`INSERT INTO notifications(id, user_id, kind, page_id, actor_id, ref, created_at, read_at) VALUES
			(5, 1, 'comment', 'p1', 2, 'c1', 10, NULL), (6, 2, 'share', 'p1', 1, '', 11, 12), (7, 1, 'mention', 'p2', 2, 'c2', 13, NULL)`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	dump := func(d *sql.DB) string {
		rows, err := d.Query(`SELECT id, user_id, kind, page_id, actor_id, ref, created_at, COALESCE(read_at, -1) FROM notifications ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var id, uid, actor, at, read int64
			var kind, page, ref string
			if err := rows.Scan(&id, &uid, &kind, &page, &actor, &ref, &at, &read); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprint(id, uid, kind, page, actor, ref, at, read))
		}
		return strings.Join(out, ",")
	}
	before := dump(d)
	d.Close()

	d, err = Open(path)
	if err != nil {
		t.Fatalf("Open v14: %v", err)
	}
	defer d.Close()
	if got := dump(d); got != before {
		t.Fatalf("notifications changed:\n%s\n%s", before, got)
	}
	var idx int
	if err := d.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'index' AND name = 'notifications_user_id' AND tbl_name = 'notifications'`).Scan(&idx); err != nil || idx != 1 {
		t.Fatalf("index = %d, %v", idx, err)
	}
	fks := map[string]string{}
	rows, err := d.Query(`SELECT "table", "from", on_delete FROM pragma_foreign_key_list('notifications')`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var tbl, from, del string
		if err := rows.Scan(&tbl, &from, &del); err != nil {
			t.Fatal(err)
		}
		fks[from] = tbl + " " + del
	}
	rows.Close()
	if fks["user_id"] != "users CASCADE" || fks["page_id"] != "pages CASCADE" {
		t.Fatalf("foreign keys = %v", fks)
	}
	var bad int
	if err := d.QueryRow(`SELECT count(*) FROM pragma_foreign_key_check`).Scan(&bad); err != nil || bad != 0 {
		t.Fatalf("foreign_key_check = %d, %v", bad, err)
	}
	for _, q := range []string{
		`INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at) VALUES (1, 'assign', 'p1', 2, 'kc1', 20)`,
		`INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at) VALUES (1, 'review_request', 'p1', 2, 'r1', 21)`,
		`DELETE FROM pages WHERE id = 'p2'`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	var left, comments, shares int
	if err := d.QueryRow(`SELECT count(*) FROM notifications WHERE page_id = 'p2'`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("page delete did not cascade: %d %v", left, err)
	}
	if err := d.QueryRow(`SELECT (SELECT count(*) FROM page_comments), (SELECT count(*) FROM page_shares)`).Scan(&comments, &shares); err != nil || comments != 1 || shares != 1 {
		t.Fatalf("comments %d shares %d %v", comments, shares, err)
	}
}
