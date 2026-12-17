package thumbs

import (
	"context"
	"fmt"
	"sync"
	"testing"
)

type results struct {
	mu   sync.Mutex
	errs []error
}

func (r *results) add(err error) {
	r.mu.Lock()
	r.errs = append(r.errs, err)
	r.mu.Unlock()
}

func (r *results) get() []error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]error(nil), r.errs...)
}

func TestOnResultReportsRenders(t *testing.T) {
	f := &fakeRenderer{fail: map[string]bool{frameURL("bad", 1, 1): true}}
	s, _ := newTestService(t, f, "ok", "bad", "gone")
	var got results
	s.OnResult(got.add)
	s.Enqueue("ok", 1, 1)
	waitFor(t, "ok@1", func() bool { return s.Has("ok", 1) })
	s.Enqueue("bad", 1, 1)
	waitFor(t, "two results", func() bool { return len(got.get()) == 2 })
	errs := got.get()
	if errs[0] != nil || errs[1] == nil {
		t.Fatalf("results = %v", errs)
	}
}

func TestOnResultSkipsUnrenderedJobs(t *testing.T) {
	f := &preflightRenderer{err: fmt.Errorf("%w: status 503", errUnavailable)}
	s, _ := newTestServiceWith(t, f, func(_ context.Context, id string, v int, o int64) string {
		if id == "hidden" {
			return ""
		}
		return frameURL(id, v, o)
	}, "p", "hidden")
	var got results
	s.OnResult(got.add)
	s.Enqueue("hidden", 1, 1)
	s.Enqueue("p", 1, 1)
	waitFor(t, "preflight", func() bool { return f.checks() == 1 })
	waitFor(t, "idle", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.running == nil && len(s.pending) == 0 })
	if errs := got.get(); len(errs) != 0 {
		t.Fatalf("skipped jobs reported: %v", errs)
	}
}
