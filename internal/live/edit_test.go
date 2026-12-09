package live

import (
	"context"
	"testing"
	"time"

	"teampages/internal/pages"
)

// A write that lands between an unlocked compute and its commit makes edit recompute, so neither is lost.
func TestEditRecomputesAfterConcurrentWrite(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	calls := 0
	seq, err := e.srv.Update(ctx, e.editor.ID, e.page.ID, Board.Name, MaxOps, func(seq int64, recs []Record) ([]Op, error) {
		calls++
		if calls == 1 {
			if _, err := e.srv.EditAsSystem(ctx, e.page.ID, Board.Name, MaxOps, func(int64, []Record) ([]Op, error) {
				return []Op{set("elements", "other", `{"n":1}`)}, nil
			}); err != nil {
				t.Fatal(err)
			}
		}
		return []Op{set("elements", "mine", `{"seen":`+itoa(len(recs))+`}`)}, nil
	})
	must(t, err)
	_, recs, err := e.srv.store.Snapshot(ctx, e.page.ID)
	must(t, err)
	got := map[string]string{}
	for _, r := range recs {
		got[r.ID] = string(r.Data)
	}
	if calls != 2 || seq != 2 || got["other"] != `{"n":1}` || got["mine"] != `{"seen":1}` {
		t.Fatalf("calls %d, seq %d, records %v", calls, seq, got)
	}
}

func itoa(n int) string { return string(rune('0' + n)) }

// A panic in fn on the locked attempt must not leave writeMu held for every other page.
func TestEditPanicReleasesLock(t *testing.T) {
	ctx := context.Background()
	e := newHTTPEnv(t)
	calls := 0
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		// Each unlocked try loses to a concurrent write, so fn finally runs under the lock and panics there.
		_, _ = e.srv.EditAsSystem(ctx, e.page.ID, Board.Name, MaxOps, func(int64, []Record) ([]Op, error) {
			calls++
			if calls > optimisticTries {
				panic("boom")
			}
			if _, err := e.srv.EditAsSystem(ctx, e.page.ID, Board.Name, MaxOps, func(int64, []Record) ([]Op, error) {
				return []Op{set("elements", "x"+itoa(calls), `{}`)}, nil
			}); err != nil {
				t.Fatal(err)
			}
			return []Op{set("elements", "mine", `{}`)}, nil
		})
	}()
	other, err := e.ps.Create(ctx, e.owner, "b2", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	must(t, err)
	done := make(chan error, 1)
	go func() {
		_, err := e.srv.EditAsSystem(ctx, other.ID, Board.Name, MaxOps, func(int64, []Record) ([]Op, error) {
			return []Op{set("elements", "a", `{}`)}, nil
		})
		done <- err
	}()
	select {
	case err := <-done:
		must(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("write on another page blocked: writeMu still held")
	}
}
