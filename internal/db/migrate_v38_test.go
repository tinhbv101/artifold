package db

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateFromV38BindsLiveDataToItsKind(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v38.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:38], ";\n") + "; PRAGMA user_version = 38; INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1)"); err != nil {
		t.Fatal(err)
	}
	first := map[string]string{"board": "elements", "sheet": "rows", "design": "artboards", "doc": "blocks", "tasks": "columns", "form": "fields", "db": "props", "dashboard": "cards"}
	want := map[string]string{}
	add := func(id, kind string, colls ...string) {
		t.Helper()
		if _, err := d.Exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES (?, 1, 't', 1, 0, 0, ?)`, id, kind); err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`INSERT INTO live_stores(page_id, seq, bytes, records, purged_seq) VALUES (?, 5, 17, ?, 2)`, id, len(colls)); err != nil {
			t.Fatal(err)
		}
		for i, c := range colls {
			if _, err := d.Exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?, ?, 'r', ?, ?, 1, 1)`, id, c, fmt.Sprintf(`{"n":%d}`, i), i+1); err != nil {
				t.Fatal(err)
			}
		}
	}
	for kind, coll := range first {
		add("live-"+kind, kind, coll)
		add("plain-"+kind, "", coll)
		want["live-"+kind], want["plain-"+kind] = kind, kind
	}
	want["plain-dashboard"] = ""
	add("forged", "", "elements", "cards", "settings")
	want["forged"] = "board"
	add("snapped", "", "comments")
	if _, err := d.Exec(`INSERT INTO live_snapshots(page_id, kind, seq, author_id, author_name, reason, records, bytes, data, created_at) VALUES
		('snapped', 'board', 1, 1, '', 'auto', 1, 1, x'00', 10), ('snapped', 'design', 2, 1, '', 'auto', 1, 1, x'00', 20)`); err != nil {
		t.Fatal(err)
	}
	want["snapped"] = "design"
	add("unknown", "", "comments")
	want["unknown"] = ""
	if _, err := d.Exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('drafted', 1, 't', 1, 0, 0, 'doc');
		INSERT INTO live_drafts(page_id, user_id, base_seq, base, records, created_at, used_at) VALUES ('drafted', 1, 0, '[]', '[]', 0, 0)`); err != nil {
		t.Fatal(err)
	}
	want["drafted"] = "doc"
	if _, err := d.Exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('unused', 1, 't', 1, 0, 0, 'dashboard'), ('never', 1, 't', 1, 0, 0, '')`); err != nil {
		t.Fatal(err)
	}
	want["unused"] = "dashboard"
	d.Close()

	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for id, kind := range want {
		var got string
		var seq, bytes, purged int
		if err := d.QueryRow(`SELECT kind, seq, bytes, purged_seq FROM live_stores WHERE page_id = ?`, id).Scan(&got, &seq, &bytes, &purged); err != nil || got != kind {
			t.Errorf("%s: kind %q %v, want %q", id, got, err, kind)
		}
		if id != "drafted" && id != "unused" && (seq != 5 || bytes != 17 || purged != 2) {
			t.Errorf("%s: store changed: seq %d bytes %d purged %d", id, seq, bytes, purged)
		}
	}
	var bound int
	if err := d.QueryRow(`SELECT count(*) FROM live_stores WHERE page_id = 'never'`).Scan(&bound); err != nil || bound != 0 {
		t.Errorf("a page that was never live is bound: %d %v", bound, err)
	}
	var records int
	if err := d.QueryRow(`SELECT count(*) FROM live_records WHERE data LIKE '{"n":%'`).Scan(&records); err != nil || records != 21 {
		t.Errorf("records after the migration = %d %v", records, err)
	}
}
