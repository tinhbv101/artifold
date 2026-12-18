package live

import (
	"context"
	"errors"
	"testing"

	"teampages/internal/pages"
)

func TestPeekNeverSeeds(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t, pages.File{Path: "board.json", Data: []byte(boardJSON)})
	v, err := e.srv.Peek(ctx, e.owner.ID, e.page.ID, "board")
	must(t, err)
	if v.Seq != 0 || len(v.Records) != 3 {
		t.Fatalf("peek = seq %d, %d records", v.Seq, len(v.Records))
	}
	if seq, err := e.srv.store.Seq(ctx, e.page.ID); err != nil || seq != 0 || e.srv.seedApplies != 0 {
		t.Fatalf("peek wrote: seq %d, applies %d, %v", seq, e.srv.seedApplies, err)
	}
	if _, err := e.srv.Peek(ctx, 999, e.page.ID, "board"); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("stranger peek = %v", err)
	}
	_, h := e.stream(t, e.versionTok(e.viewer.ID), 0)
	v, err = e.srv.Peek(ctx, e.owner.ID, e.page.ID, "board")
	must(t, err)
	if v.Seq != h.Seq || len(v.Records) != 3 {
		t.Fatalf("peek after open = seq %d, %d records", v.Seq, len(v.Records))
	}
}
