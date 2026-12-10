package thumbs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRenderer struct {
	mu      sync.Mutex
	urls    []string
	fail    map[string]bool
	block   map[string]chan struct{}
	started chan string
}

func (f *fakeRenderer) Render(ctx context.Context, url string) ([]byte, error) {
	f.mu.Lock()
	f.urls = append(f.urls, url)
	ch := f.block[url]
	failing := f.fail[url]
	f.mu.Unlock()
	if f.started != nil {
		f.started <- url
	}
	if ch != nil {
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if failing {
		return nil, errors.New("fake failure")
	}
	return []byte("jpeg-bytes"), nil
}

func (f *fakeRenderer) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.urls)
}

func frameURL(id string, v int, owner int64) string {
	return fmt.Sprintf("http://frame.test/%s/%d?o=%d", id, v, owner)
}

// ctxFrameURL adapts frameURL to the service's signature.
func ctxFrameURL(_ context.Context, id string, v int, owner int64) string {
	return frameURL(id, v, owner)
}

func newTestService(t *testing.T, r Renderer, pages ...string) (*Service, string) {
	t.Helper()
	return newTestServiceWith(t, r, ctxFrameURL, pages...)
}

func newTestServiceWith(t *testing.T, r Renderer, frame func(context.Context, string, int, int64) string, pages ...string) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	for _, p := range pages {
		if err := os.MkdirAll(filepath.Join(dir, "pages", p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(dir, r, frame)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return s, dir
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPath(t *testing.T) {
	if got, want := Path("/d", "p", 3), filepath.Join("/d", "pages", "p", "thumbs", "3.jpg"); got != want {
		t.Fatalf("Path = %q, want %q", got, want)
	}
	for _, tc := range []struct {
		id string
		v  int
	}{{"", 1}, {".", 1}, {"..", 1}, {"a/b", 1}, {`a\b`, 1}, {"a..b", 1}, {"p", 0}, {"p", -1}} {
		if got := Path("/d", tc.id, tc.v); got != "" {
			t.Errorf("Path(%q, %d) = %q, want empty", tc.id, tc.v, got)
		}
	}
}

func TestRenderWritesFileAndRemovesOlder(t *testing.T) {
	f := &fakeRenderer{}
	s, dir := newTestService(t, f, "p")
	s.Enqueue("p", 1, 7)
	waitFor(t, "p@1", func() bool { return s.Has("p", 1) })
	if b, err := os.ReadFile(Path(dir, "p", 1)); err != nil || string(b) != "jpeg-bytes" {
		t.Fatalf("file = %q, %v", b, err)
	}
	s.Enqueue("p", 2, 7)
	waitFor(t, "p@2", func() bool { return s.Has("p", 2) })
	waitFor(t, "p@1 removed", func() bool { return !s.Has("p", 1) })
	if _, err := os.Stat(filepath.Join(dir, "pages", "p", "thumbs", "1.jpg")); !os.IsNotExist(err) {
		t.Fatalf("1.jpg still present: %v", err)
	}
	if got, want := f.calls(), []string{frameURL("p", 1, 7), frameURL("p", 2, 7)}; !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

func TestEnqueueDedupesAndSupersedes(t *testing.T) {
	release := make(chan struct{})
	f := &fakeRenderer{block: map[string]chan struct{}{frameURL("q", 1, 1): release}, started: make(chan string, 8)}
	s, _ := newTestService(t, f, "p", "q")
	s.Enqueue("q", 1, 1)
	<-f.started
	for range 3 {
		s.Enqueue("p", 1, 1)
	}
	s.Enqueue("p", 2, 1)
	close(release)
	waitFor(t, "p@2", func() bool { return s.Has("p", 2) })
	if got, want := f.calls(), []string{frameURL("q", 1, 1), frameURL("p", 2, 1)}; !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if s.Has("p", 1) {
		t.Fatal("p@1 should never be rendered")
	}
}

func TestEnqueueSkipsInFlightDuplicate(t *testing.T) {
	release := make(chan struct{})
	f := &fakeRenderer{block: map[string]chan struct{}{frameURL("p", 1, 1): release}, started: make(chan string, 8)}
	s, _ := newTestService(t, f, "p")
	s.Enqueue("p", 1, 1)
	<-f.started
	s.Enqueue("p", 1, 1)
	close(release)
	waitFor(t, "p@1", func() bool { return s.Has("p", 1) })
	s.mu.Lock()
	n := len(s.pending)
	s.mu.Unlock()
	if n != 0 || len(f.calls()) != 1 {
		t.Fatalf("pending = %d, calls = %v", n, f.calls())
	}
}

func TestFailedRenderIsNotRetried(t *testing.T) {
	f := &fakeRenderer{fail: map[string]bool{frameURL("p", 1, 1): true}}
	s, _ := newTestService(t, f, "p")
	s.Enqueue("p", 1, 1)
	waitFor(t, "failure recorded", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.failed[job{id: "p", version: 1}]
	})
	s.Enqueue("p", 1, 1)
	s.mu.Lock()
	n := len(s.pending)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("failed page re-queued: pending = %d", n)
	}
	if got := f.calls(); len(got) != 1 {
		t.Fatalf("calls = %v, want one", got)
	}
	if s.Has("p", 1) {
		t.Fatal("Has true after failed render")
	}
}

func TestDisabledServiceDoesNothing(t *testing.T) {
	s, dir := newTestService(t, nil, "p")
	s.Enqueue("p", 1, 1)
	s.mu.Lock()
	n := len(s.pending)
	s.mu.Unlock()
	if n != 0 {
		t.Fatalf("pending = %d", n)
	}
	if _, err := os.Stat(filepath.Join(dir, "pages", "p", "thumbs")); !os.IsNotExist(err) {
		t.Fatalf("thumbs folder created: %v", err)
	}
	// Has still reads the disk when rendering is off.
	if err := os.MkdirAll(filepath.Dir(Path(dir, "p", 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(Path(dir, "p", 1), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !s.Has("p", 1) {
		t.Fatal("Has false for existing file")
	}
}

func TestAtomicWrite(t *testing.T) {
	f := &fakeRenderer{}
	s, dir := newTestService(t, f, "p")
	s.Enqueue("p", 1, 1)
	waitFor(t, "p@1", func() bool { return s.Has("p", 1) })
	tmps, err := filepath.Glob(filepath.Join(dir, "pages", "p", "thumbs", "*.tmp"))
	if err != nil || len(tmps) != 0 {
		t.Fatalf("tmp files left: %v, %v", tmps, err)
	}
}

func TestPurgedPageIsNotRecreated(t *testing.T) {
	f := &fakeRenderer{}
	s, dir := newTestService(t, f, "q")
	s.Enqueue("gone", 1, 1)
	s.Enqueue("q", 1, 1)
	waitFor(t, "both rendered", func() bool { return len(f.calls()) == 2 && s.Has("q", 1) })
	waitFor(t, "queue drained", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.pending) == 0 && s.running == nil
	})
	if _, err := os.Stat(filepath.Join(dir, "pages", "gone")); !os.IsNotExist(err) {
		t.Fatalf("purged page folder recreated: %v", err)
	}
}

func TestInvalidIDIsNoOp(t *testing.T) {
	f := &fakeRenderer{}
	s, _ := newTestService(t, f, "p")
	s.Enqueue("../p", 1, 1)
	s.Enqueue("p", 0, 1)
	s.mu.Lock()
	n := len(s.pending)
	s.mu.Unlock()
	if n != 0 || s.Has("../p", 1) {
		t.Fatalf("invalid enqueue accepted: pending = %d", n)
	}
}

func TestRunCancelsInFlightRender(t *testing.T) {
	f := &fakeRenderer{block: map[string]chan struct{}{frameURL("p", 1, 1): make(chan struct{})}, started: make(chan string, 1)}
	dir := t.TempDir()
	s := NewService(dir, f, ctxFrameURL)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	s.Enqueue("p", 1, 1)
	<-f.started
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after cancel")
	}
}

func waitIdle(t *testing.T, s *Service) {
	t.Helper()
	waitFor(t, "queue drained", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.pending) == 0 && s.running == nil
	})
}

func TestPagePurgedDuringRenderIsNotRecreated(t *testing.T) {
	release := make(chan struct{})
	f := &fakeRenderer{block: map[string]chan struct{}{frameURL("p", 1, 1): release}, started: make(chan string, 1)}
	s, dir := newTestService(t, f, "p")
	s.Enqueue("p", 1, 1)
	<-f.started
	if err := os.RemoveAll(filepath.Join(dir, "pages", "p")); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitIdle(t, s)
	if _, err := os.Stat(filepath.Join(dir, "pages", "p")); !os.IsNotExist(err) {
		t.Fatalf("purged page folder recreated: %v", err)
	}
}

func TestOlderVersionDoesNotReplaceNewer(t *testing.T) {
	f := &fakeRenderer{}
	s, _ := newTestService(t, f, "p")
	s.Enqueue("p", 2, 1)
	waitFor(t, "p@2", func() bool { return s.Has("p", 2) })
	s.Enqueue("p", 1, 1)
	waitFor(t, "p@1 attempted", func() bool { return len(f.calls()) == 2 })
	waitIdle(t, s)
	if !s.Has("p", 2) || s.Has("p", 1) {
		t.Fatalf("Has(2) = %v, Has(1) = %v", s.Has("p", 2), s.Has("p", 1))
	}
}

func TestEmptyFrameURLSkipsWithoutFailing(t *testing.T) {
	f := &fakeRenderer{}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "pages", "gone"), 0o755); err != nil {
		t.Fatal(err)
	}
	asked := make(chan struct{}, 1)
	s := NewService(dir, f, func(context.Context, string, int, int64) string { asked <- struct{}{}; return "" })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	s.Enqueue("gone", 1, 1)
	<-asked
	waitFor(t, "job finished", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.running == nil && len(s.pending) == 0
	})
	s.mu.Lock()
	failed := s.failed[job{id: "gone", version: 1}]
	s.mu.Unlock()
	if failed || len(f.calls()) != 0 || s.Has("gone", 1) {
		t.Fatalf("failed = %v, calls = %v, has = %v", failed, f.calls(), s.Has("gone", 1))
	}
}

type flipRenderer struct{ gone *atomic.Bool }

func (f flipRenderer) Render(context.Context, string) ([]byte, error) {
	f.gone.Store(true)
	return []byte("jpeg-bytes"), nil
}

func TestFrameURLRecheckedAfterRender(t *testing.T) {
	var gone atomic.Bool
	s, _ := newTestServiceWith(t, flipRenderer{&gone}, func(_ context.Context, id string, v int, o int64) string {
		if gone.Load() {
			return ""
		}
		return frameURL(id, v, o)
	}, "p")
	s.Enqueue("p", 1, 1)
	waitFor(t, "render ran", gone.Load)
	waitFor(t, "job finished", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.running == nil && len(s.pending) == 0
	})
	s.mu.Lock()
	failed := s.failed[job{id: "p", version: 1}]
	s.mu.Unlock()
	if failed || s.Has("p", 1) {
		t.Fatalf("failed = %v, has = %v", failed, s.Has("p", 1))
	}
}

// preflightRenderer is a fakeRenderer whose pre-render check returns err.
type preflightRenderer struct {
	fakeRenderer
	mu  sync.Mutex
	err error
	n   int
}

func (p *preflightRenderer) Preflight(context.Context, string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.n++
	return p.err
}

func (p *preflightRenderer) checks() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.n
}

func TestPreflightTransientFailureSkipsWithoutFailing(t *testing.T) {
	f := &preflightRenderer{err: fmt.Errorf("%w: status 503", errUnavailable)}
	s, _ := newTestService(t, f, "p")
	s.Enqueue("p", 1, 1)
	waitFor(t, "preflight", func() bool { return f.checks() == 1 })
	waitFor(t, "job done", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.running == nil && len(s.pending) == 0 })
	if len(f.calls()) != 0 || s.Has("p", 1) {
		t.Fatalf("rendered despite failed preflight: calls = %v", f.calls())
	}
	s.mu.Lock()
	failed := s.failed[job{id: "p", version: 1}]
	s.mu.Unlock()
	if failed {
		t.Fatal("transient preflight failure marked the version failed")
	}
	f.mu.Lock()
	f.err = nil
	f.mu.Unlock()
	s.Enqueue("p", 1, 1)
	waitFor(t, "p@1", func() bool { return s.Has("p", 1) })
}

func TestPreflightRejectionMarksFailed(t *testing.T) {
	f := &preflightRenderer{err: errors.New("preflight: status 404")}
	s, _ := newTestService(t, f, "p")
	s.Enqueue("p", 1, 1)
	waitFor(t, "failure recorded", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.failed[job{id: "p", version: 1}]
	})
	if len(f.calls()) != 0 || s.Has("p", 1) {
		t.Fatalf("rendered despite rejected preflight: calls = %v", f.calls())
	}
}
