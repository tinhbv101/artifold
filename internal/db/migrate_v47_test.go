package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func openV46(t *testing.T, seed string) *sql.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "v46.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:46], ";\n") + `; PRAGMA user_version = 46;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p1', 1, 'one', 1, 1, 1), ('p2', 1, 'two', 1, 1, 1);` + seed); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func TestMigrateToV47QueuesFilesAndIndexesComments(t *testing.T) {
	d := openV46(t, `
		INSERT INTO attachments(id, page_id, uploader_id, name, size, content_type, created_at) VALUES
			(1, 'p1', 1, 'a.pdf', 1, 'application/pdf', 1), (2, 'p1', 1, 'b.png', 1, 'image/png', 1), (3, 'p2', 1, 'c.csv', 1, 'text/csv', 1);
		INSERT INTO attachment_comments(id, attachment_id, user_id, body, created_at) VALUES (1, 1, 1, 'fromfile', 1);
		INSERT INTO page_comments(id, page_id, user_id, body, created_at) VALUES (1, 'p1', 1, 'frompage', 1);
		INSERT INTO page_guest_comments(id, page_id, name, body, created_at) VALUES (1, 'p1', 'g', 'fromguest', 1);
		INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES
			('p1', 'comments', 'l1', '{"text":"fromlive"}', 1, 1, 1, 0), ('p1', 'comments', 'l2', '{bad', 2, 1, 1, 0),
			('p1', 'comments', 'l3', NULL, 3, 1, 1, 1), ('p1', 'comments', 'l4', '{"text":"wasgone","gone":1}', 4, 1, 1, 0),
			('p1', 'cards', 'c1', '{"text":"notacomment"}', 5, 1, 1, 0);`)
	one := func(want, query string) {
		t.Helper()
		var got sql.NullString
		if err := d.QueryRow(query).Scan(&got); err != nil || got.String != want {
			t.Errorf("%s = %q %v, want %q", query, got.String, err, want)
		}
	}
	run := func(q string) {
		t.Helper()
		if _, err := d.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	found := func(want, word string) {
		t.Helper()
		one(want, `SELECT coalesce(group_concat(r.kind || ':' || r.ref), '') FROM comment_search s JOIN comment_refs r ON r.id = s.rowid WHERE comment_search MATCH '"`+word+`"'`)
	}
	one("1 waiting,3 waiting", `SELECT group_concat(attachment_id || ' ' || state) FROM (SELECT * FROM file_reads ORDER BY attachment_id)`)
	found("page:1", "frompage")
	found("guest:1", "fromguest")
	found("file:1", "fromfile")
	found("live:l1", "fromlive")
	found("", "wasgone")
	found("", "notacomment")

	run(`UPDATE page_comments SET body = 'Điều khoản ' || char(2) || 'mới'`)
	found("", "frompage")
	found("page:1", "khoan")
	one("0", `SELECT count(*) FROM comment_search WHERE instr(body, char(2))`)
	run(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES ('p1', 'comments', 'l1', '{"text":"edited"}', 6, 1, 1, 0)
		ON CONFLICT(page_id, coll, id) DO UPDATE SET data = excluded.data, deleted = excluded.deleted`)
	found("", "fromlive")
	found("live:l1", "edited")
	run(`UPDATE live_records SET data = '{"text":"edited","gone":1}' WHERE id = 'l1'`)
	found("", "edited")
	run(`UPDATE live_records SET data = '{"text":"back"}' WHERE id = 'l1'`)
	found("live:l1", "back")
	run(`UPDATE live_records SET data = '{bad' WHERE id = 'l1'`)
	found("", "back")

	run(`INSERT INTO file_search(rowid, body) SELECT id, 'oldtext' FROM file_reads WHERE attachment_id = 1`)
	var old, fresh int64
	if err := d.QueryRow(`SELECT id FROM file_reads WHERE attachment_id = 3`).Scan(&old); err != nil {
		t.Fatal(err)
	}
	run(`DELETE FROM attachments WHERE id = 3; INSERT INTO attachments(id, page_id, uploader_id, name, size, content_type, created_at) VALUES (3, 'p2', 1, 'd.csv', 1, 'text/csv', 1)`)
	if err := d.QueryRow(`SELECT id FROM file_reads WHERE attachment_id = 3`).Scan(&fresh); err != nil || fresh == old {
		t.Errorf("a new file took the read of a deleted one: %d %d %v", old, fresh, err)
	}

	run(`DELETE FROM pages WHERE id = 'p1'`)
	one("0", `SELECT count(*) FROM file_search`)
	one("0", `SELECT count(*) FROM comment_refs`)
	one("0", `SELECT count(*) FROM comment_search`)
	one("3", `SELECT group_concat(attachment_id) FROM file_reads`)
}
