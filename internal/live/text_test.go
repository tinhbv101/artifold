package live

import (
	"context"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"teampages/internal/search"
)

func TestBoardText(t *testing.T) {
	recs := []Record{
		{Coll: "meta", ID: "board", Data: json.RawMessage(`{"title":"Sprint plan","order":["e1"]}`)},
		{Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"Ship search"}`)},
		{Coll: "elements", ID: "e2", Data: json.RawMessage(`{"type":"arrow","label":"blocks"}`)},
		{Coll: "elements", ID: "e3", Data: json.RawMessage(`{"type":"table","x":0,"y":0,
			"cols":{"c1":{"at":0},"c2":{"at":1}},"rows":{"r1":{"at":1,"c1":"Owner","c2":"Due"},"r2":{"at":2,"c1":"An","c2":12}}}`)},
		{Coll: "elements", ID: "e4", Data: json.RawMessage(`{"type":"stroke","x":0,"y":0,"points":[1,2]}`)},
		{Coll: "elements", ID: "gone", Deleted: true},
	}
	want := "Sprint plan Ship search blocks Owner Due An 12"
	if got := BoardText(recs); got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if Board.Text == nil {
		t.Error("Board.Text is not set")
	}
}

func TestOnCommitFiresAfterAppliedWrites(t *testing.T) {
	c := context.Background()
	e := newHTTPEnv(t)
	var got []string
	var created []Record
	e.srv.OnCommit(func(id, kind string, a Author, res Result) {
		got = append(got, id+"/"+kind+"/"+a.Name)
		created = append(created, res.Created...)
	})
	a := Author{ID: e.owner.ID, Name: "o"}
	el := set("elements", "e1", `{"type":"text","x":0,"y":0,"text":"hi"}`)
	if _, err := e.srv.write(c, e.page.ID, "board", a, []Op{el}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.write(c, e.page.ID, "board", a, []Op{set("elements", "bad", `[1]`)}); err == nil {
		t.Fatal("non-object record: want refusal")
	}
	// A patch of a missing record applies nothing.
	miss := Op{Op: "patch", Coll: "elements", ID: "nope", Fields: map[string]json.RawMessage{"x": json.RawMessage(`1`)}}
	if _, err := e.srv.write(c, e.page.ID, "board", a, []Op{miss}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != e.page.ID+"/board/o" {
		t.Fatalf("calls = %v, want one for the applied batch", got)
	}
	if len(created) != 1 || created[0].ID != "e1" {
		t.Errorf("created = %+v", created)
	}
}

// Review Focus #5: a burst of edits through the real commit path never waits on, or triggers, a render per edit.
func TestCommitBurstDoesNotWaitOnIndexer(t *testing.T) {
	c := context.Background()
	e := newHTTPEnv(t)
	release, entered := make(chan struct{}), make(chan struct{}, 1)
	var renders atomic.Int32
	render := func(ctx context.Context, id string) (string, string, bool, error) {
		renders.Add(1)
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
		return "t", "b", true, nil
	}
	idx := search.NewIndexer(e.ps.SearchIndex(), render, time.Now)
	e.srv.OnCommit(func(id, _ string, _ Author, _ Result) { idx.EnqueueLive(id) })
	ctx, cancel := context.WithCancel(c)
	done := make(chan struct{})
	go func() { idx.Run(ctx); close(done) }()
	idx.Enqueue("busy")
	<-entered

	a := Author{ID: e.owner.ID, Name: "o"}
	start := time.Now()
	for i := range 100 {
		el := set("elements", "e1", fmt.Sprintf(`{"type":"text","x":%d,"y":0,"text":"hi"}`, i))
		if _, err := e.srv.write(c, e.page.ID, "board", a, []Op{el}); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("100 writes took %v with the indexer stuck", d)
	}
	if n := renders.Load(); n != 1 {
		t.Errorf("renders = %d, want only the parked one", n)
	}
	close(release)
	cancel()
	<-done
}
