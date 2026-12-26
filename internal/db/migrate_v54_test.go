package db

import (
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateToV54AddsPollVotesToAFilledDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "v53.db")
	d, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(strings.Join(migrations[:53], ";\n") + `; PRAGMA user_version = 53;
		INSERT INTO users(id, email, created_at) VALUES (1, 'a@example.test', 1), (2, 'b@example.test', 1);
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('p', 1, 'P', 1, 1, 1, 'doc'), ('q', 1, 'Q', 1, 1, 1, 'doc')`); err != nil {
		t.Fatal(err)
	}
	d.Close()
	if d, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	votes := func(want int) {
		t.Helper()
		var got int
		if err := d.QueryRow(`SELECT count(*) FROM poll_votes`).Scan(&got); err != nil || got != want {
			t.Errorf("votes = %d %v, want %d", got, err, want)
		}
	}
	votes(0)
	if _, err := d.Exec(`INSERT INTO poll_votes(page_id, block_id, user_id, choice_id) VALUES ('p', 'b1', 1, 'c1')`); err == nil {
		t.Error("a vote was stored without the poll the voter saw")
	}
	if _, err := d.Exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES ('q', 'blocks', 'b1', NULL, 1, 1, 1, 1);
		INSERT INTO poll_terms(page_id, block_id, round, poll, words) VALUES ('p', 'b1', 'r', '{}', '{}'), ('q', 'b1', 'r', '{}', '{}'), ('q', 'b2', 'r', '{}', '{}');
		INSERT INTO poll_votes(page_id, block_id, user_id, choice_id) VALUES ('q', 'b2', 1, 'c1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO poll_votes(page_id, block_id, user_id, choice_id, anon) VALUES ('p', 'b1', 1, 'c1', 0), ('p', 'b1', 2, 'c1', 1), ('q', 'b1', 2, 'c1', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO poll_votes(page_id, block_id, user_id, choice_id, anon) VALUES ('p', 'b1', 1, 'c1', 1)`); err == nil {
		t.Error("the same vote was stored twice")
	}
	if _, err := d.Exec(`DELETE FROM pages WHERE id = 'p'`); err != nil {
		t.Fatal(err)
	}
	votes(2)
	var kept int
	if _, err := d.Exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES ('q', 'blocks', 'b9', NULL, 1, 1, 1, 1);
		INSERT INTO poll_terms(page_id, block_id, round, poll, words) VALUES ('q', 'b9', 'r', '{}', '{}');
		INSERT INTO poll_cleared(page_id, block_id, at) VALUES ('q', 'b9', 1);
		DELETE FROM live_records WHERE id = 'b9'`); err != nil {
		t.Fatal(err)
	}
	if err := d.QueryRow(`SELECT (SELECT count(*) FROM poll_terms WHERE block_id = 'b9') + (SELECT count(*) FROM poll_cleared)`).Scan(&kept); err != nil || kept != 0 {
		t.Errorf("a purged block left %d records of its poll: %v", kept, err)
	}
	if _, err := d.Exec(`DELETE FROM users WHERE id = 2`); err != nil {
		t.Fatal(err)
	}
	votes(1)
	if _, err := d.Exec(`DELETE FROM poll_terms WHERE block_id = 'b2'`); err != nil {
		t.Fatal(err)
	}
	votes(0)
}
