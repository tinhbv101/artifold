package export

import (
	"context"
	"errors"
	"testing"
)

func TestOnResultCountsRendersOnly(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "")
	var got []error
	f.svc.OnResult(func(err error) { got = append(got, err) })

	if _, err := f.svc.Export(ctx, 1, "p1", "png", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Export(ctx, 1, "missing", "png", ""); err == nil {
		t.Fatal("missing page exported")
	}
	if _, err := f.svc.Export(ctx, 1, "p1", "xlsx", ""); err == nil {
		t.Fatal("bad format exported")
	}
	pc := &preflightCapturer{err: errors.New("preflight: status 500")}
	f.svc.c = pc
	if _, err := f.svc.Export(ctx, 1, "p1", "png", ""); err == nil {
		t.Fatal("failed preflight exported")
	}
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := f.svc.Export(cctx, 1, "p1", "png", ""); err == nil {
		t.Fatal("canceled export succeeded")
	}
	if len(got) != 2 || got[0] != nil || got[1] == nil {
		t.Fatalf("results = %v", got)
	}
}
