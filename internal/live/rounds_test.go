package live_test

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/doc"
)

type recordedRound struct {
	Start   map[string]json.RawMessage
	Batches []struct {
		Who        string
		Ops        []live.Op
		Seq        int64
		Skipped    []string
		Unfollowed []string
		Moves      []live.Move
		Changed    map[string]json.RawMessage
	}
}

type docEnv struct {
	db *sql.DB
	s  *live.Store
}

func newDocEnv(t *testing.T) docEnv {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	for id := range 4 {
		if _, err := d.Exec(`INSERT INTO users (id, email, name, created_at) VALUES (?, ?, 'A', 0)`, id+1, fmt.Sprintf("u%d@example.com", id)); err != nil {
			t.Fatal(err)
		}
	}
	return docEnv{d, live.NewStore(d, time.Now)}
}

func (e docEnv) page(t *testing.T, id string, blocks map[string]json.RawMessage) {
	t.Helper()
	if _, err := e.db.Exec(`INSERT INTO pages (id, owner_id, title, current_version, created_at, updated_at, live_kind)
		VALUES (?, 1, 't', 1, 0, 0, 'doc')`, id); err != nil {
		t.Fatal(err)
	}
	var ops []live.Op
	for _, id := range slices.Sorted(maps.Keys(blocks)) {
		ops = append(ops, live.Op{Op: "set", Coll: "blocks", ID: id, Data: blocks[id]})
	}
	if _, err := e.s.ApplyAs(context.Background(), id, live.Author{ID: 4}, ops, doc.Kind); err != nil {
		t.Fatal(err)
	}
}

// plainBlock is the block without who suggested what and when, which only the server fills in.
func plainBlock(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	if len(raw) == 0 || string(raw) == "null" {
		return "gone"
	}
	var d struct {
		At, Type string
		Level    int
		Runs     []doc.Run
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	for i := range d.Runs {
		d.Runs[i].U, d.Runs[i].N, d.Runs[i].W = 0, "", 0
	}
	d.Runs = doc.Normalize(d.Runs)
	out, _ := json.Marshal(d)
	return string(out)
}

func jsonOf(t *testing.T, moves []live.Move) string {
	t.Helper()
	b, err := json.Marshal(moves)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTheServerDoesWhatTheRecordedRoundsSay(t *testing.T) {
	var rounds []recordedRound
	for _, file := range strings.Split(cmp.Or(os.Getenv("DOC_ROUNDS"), "../runtimes/testdata/doc_rounds.json,../runtimes/testdata/doc_find_rounds.json"), ",") {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var list []recordedRound
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatal(err)
		}
		rounds = append(rounds, list...)
	}
	ctx, e := context.Background(), newDocEnv(t)
	for i, round := range rounds {
		page := fmt.Sprint("r", i)
		e.page(t, page, round.Start)
		for n, b := range round.Batches {
			res, err := e.s.ApplyAs(ctx, page, live.Author{ID: int64(b.Who[1]-'0') + 1, Name: b.Who}, b.Ops, doc.Kind)
			if err != nil {
				t.Fatalf("round %d batch %d: %v", i, n, err)
			}
			if res.Seq != b.Seq || !slices.Equal(res.Skipped, b.Skipped) {
				t.Errorf("round %d batch %d: seq %d skipped %v, want %d %v", i, n, res.Seq, res.Skipped, b.Seq, b.Skipped)
			}
			if got, want := fmt.Sprint(jsonOf(t, res.Moves), res.Unfollowed), fmt.Sprint(jsonOf(t, b.Moves), b.Unfollowed); got != want {
				t.Errorf("round %d batch %d moves:\n got %s\nwant %s", i, n, got, want)
			}
			got := map[string]string{}
			for _, r := range res.Applied {
				got[r.ID] = plainBlock(t, r.Data)
			}
			for id, want := range b.Changed {
				if w := plainBlock(t, want); got[id] != w {
					t.Fatalf("round %d batch %d block %s:\n got %s\nwant %s", i, n, id, got[id], w)
				}
			}
		}
	}
}
