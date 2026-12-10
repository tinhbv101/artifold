package thumbs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func liveFrameURL(_ context.Context, id string) string { return "http://frame.test/live/" + id }

// timedRenderer records when each render started.
type timedRenderer struct {
	mu   sync.Mutex
	at   []time.Time
	fail bool
}

func (r *timedRenderer) Render(context.Context, string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.at = append(r.at, time.Now())
	if r.fail {
		return nil, fmt.Errorf("fake failure")
	}
	return []byte("live-jpeg"), nil
}

func (r *timedRenderer) times() []time.Time {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Time(nil), r.at...)
}

// hookRenderer runs after once each render finishes.
type hookRenderer struct {
	n     atomic.Int32
	after func()
}

func (r *hookRenderer) Render(context.Context, string) ([]byte, error) {
	r.n.Add(1)
	r.after()
	return []byte("live-jpeg"), nil
}

func newLiveService(t *testing.T, r Renderer, every time.Duration, frame func(context.Context, string) string, pages ...string) (*Service, string) {
	t.Helper()
	dir := t.TempDir()
	for _, p := range pages {
		if err := os.MkdirAll(filepath.Join(dir, "pages", p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s := NewService(dir, r, ctxFrameURL)
	s.SetLive(frame, every)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return s, dir
}

func TestLivePath(t *testing.T) {
	if got, want := LivePath("/d", "p"), filepath.Join("/d", "pages", "p", "thumbs", "live.jpg"); got != want {
		t.Fatalf("LivePath = %q, want %q", got, want)
	}
	for _, id := range []string{"", ".", "../p", "a/b"} {
		if LivePath("/d", id) != "" {
			t.Errorf("LivePath(%q) accepted", id)
		}
	}
}

func TestLiveEvery(t *testing.T) {
	if LiveEvery != 5*time.Minute {
		t.Fatalf("LiveEvery = %v", LiveEvery)
	}
}

func TestLiveBurstRendersOnceAfterDelay(t *testing.T) {
	const every = 150 * time.Millisecond
	r := &timedRenderer{}
	s, dir := newLiveService(t, r, every, liveFrameURL, "p")
	start := time.Now()
	for range 100 {
		s.EnqueueLive("p")
	}
	waitFor(t, "first live render", func() bool { return s.HasLive("p") })
	time.Sleep(2 * every)
	got := r.times()
	if len(got) != 1 {
		t.Fatalf("burst rendered %d times", len(got))
	}
	if d := got[0].Sub(start); d < every {
		t.Errorf("first render after %v, want >= %v", d, every)
	}
	b, err := os.ReadFile(LivePath(dir, "p"))
	if err != nil || string(b) != "live-jpeg" {
		t.Fatalf("live.jpg = %q, %v", b, err)
	}
	if tmps, _ := filepath.Glob(filepath.Join(dir, "pages", "p", "thumbs", "*.tmp")); len(tmps) != 0 {
		t.Errorf("tmp files left: %v", tmps)
	}

	// An edit after the render waits a full window again.
	s.EnqueueLive("p")
	waitFor(t, "second live render", func() bool { return len(r.times()) == 2 })
	if d := r.times()[1].Sub(got[0]); d < every {
		t.Errorf("second render %v after the first, want >= %v", d, every)
	}
}

func TestLiveFailureIsRetriedOnNextEdit(t *testing.T) {
	r := &timedRenderer{fail: true}
	s, _ := newLiveService(t, r, 10*time.Millisecond, liveFrameURL, "p")
	s.EnqueueLive("p")
	waitFor(t, "failed render", func() bool { return len(r.times()) == 1 })
	r.mu.Lock()
	r.fail = false
	r.mu.Unlock()
	s.EnqueueLive("p")
	waitFor(t, "retried render", func() bool { return s.HasLive("p") })
}

func TestBackfillLiveIsImmediateAndSkipsExisting(t *testing.T) {
	r := &timedRenderer{}
	s, dir := newLiveService(t, r, time.Hour, liveFrameURL, "p", "q")
	if err := os.MkdirAll(filepath.Dir(LivePath(dir, "q")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LivePath(dir, "q"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.BackfillLive("q")
	s.BackfillLive("p")
	waitFor(t, "backfill render", func() bool { return s.HasLive("p") })
	waitIdle(t, s)
	if n := len(r.times()); n != 1 {
		t.Fatalf("renders = %d, want 1", n)
	}
}

func TestLiveSkippedWhenFrameURLEmpty(t *testing.T) {
	var mu sync.Mutex
	gone := false
	frame := func(ctx context.Context, id string) string {
		mu.Lock()
		defer mu.Unlock()
		if gone {
			return ""
		}
		return liveFrameURL(ctx, id)
	}
	// Gone after the render: the recheck drops the result.
	r := &hookRenderer{after: func() { mu.Lock(); gone = true; mu.Unlock() }}
	s, _ := newLiveService(t, r, time.Millisecond, frame, "p")
	s.EnqueueLive("p")
	waitFor(t, "render", func() bool { return r.n.Load() == 1 })
	waitIdle(t, s)
	if s.HasLive("p") {
		t.Fatal("stored a thumbnail for a page that became unrenderable")
	}
}

func TestLivePurgedPageIsNotRecreated(t *testing.T) {
	r := &timedRenderer{}
	s, dir := newLiveService(t, r, time.Millisecond, liveFrameURL)
	s.EnqueueLive("gone")
	waitFor(t, "render", func() bool { return len(r.times()) == 1 })
	waitIdle(t, s)
	if _, err := os.Stat(filepath.Join(dir, "pages", "gone")); !os.IsNotExist(err) {
		t.Fatalf("purged page folder recreated: %v", err)
	}
}

func TestLiveQueueStartsNoGoroutinePerPage(t *testing.T) {
	s, _ := newLiveService(t, &timedRenderer{}, time.Hour, liveFrameURL)
	before := runtime.NumGoroutine()
	for i := range 500 {
		s.EnqueueLive(fmt.Sprintf("p%d", i))
	}
	time.Sleep(20 * time.Millisecond)
	if after := runtime.NumGoroutine(); after > before+2 {
		t.Fatalf("goroutines %d -> %d", before, after)
	}
}

func TestLiveDisabledWithoutRendererOrFrame(t *testing.T) {
	s := NewService(t.TempDir(), nil, ctxFrameURL)
	s.SetLive(liveFrameURL, time.Millisecond)
	s.EnqueueLive("p")
	s2 := NewService(t.TempDir(), &timedRenderer{}, ctxFrameURL)
	s2.EnqueueLive("p")
	if len(s.liveDue)+len(s2.liveDue) != 0 {
		t.Fatal("disabled service queued a live job")
	}
}

func TestRev(t *testing.T) {
	dir := t.TempDir()
	s := NewService(dir, nil, ctxFrameURL)
	if s.Rev("p", 1, false) != 0 || s.Rev("p", 1, true) != 0 {
		t.Fatal("rev for missing files")
	}
	mt := time.Unix(1_800_000_000, 0)
	for _, p := range []string{Path(dir, "p", 1), LivePath(dir, "p")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, mt, mt); err != nil {
			t.Fatal(err)
		}
		mt = mt.Add(time.Hour)
	}
	if got := s.Rev("p", 1, false); got != 1_800_000_000 {
		t.Errorf("version rev = %d", got)
	}
	if got := s.Rev("p", 1, true); got != 1_800_003_600 {
		t.Errorf("live rev = %d", got)
	}
}

func TestEnqueueLiveNowIgnoresThrottleAndExistingFile(t *testing.T) {
	r := &timedRenderer{}
	s, dir := newLiveService(t, r, time.Hour, liveFrameURL, "p")
	if err := os.MkdirAll(filepath.Dir(LivePath(dir, "p")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LivePath(dir, "p"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.EnqueueLive("p")
	s.EnqueueLiveNow("p")
	waitFor(t, "immediate render", func() bool { return len(r.times()) == 1 })
	waitIdle(t, s)
	if b, _ := os.ReadFile(LivePath(dir, "p")); string(b) != "live-jpeg" {
		t.Fatalf("live.jpg = %q", b)
	}
}

func TestEnqueueLiveWakesOnlyOnScheduleChange(t *testing.T) {
	s := NewService(t.TempDir(), &timedRenderer{}, ctxFrameURL)
	s.SetLive(liveFrameURL, time.Hour)
	s.EnqueueLive("p")
	if len(s.wake) != 1 {
		t.Fatal("new schedule did not wake the worker")
	}
	<-s.wake
	s.EnqueueLive("p")
	if len(s.wake) != 0 {
		t.Fatal("unchanged schedule woke the worker")
	}
	s.EnqueueLiveNow("p")
	if len(s.wake) != 1 {
		t.Fatal("earlier schedule did not wake the worker")
	}
}

func TestDropLive(t *testing.T) {
	dir := t.TempDir()
	s := NewService(dir, nil, ctxFrameURL)
	if err := os.MkdirAll(filepath.Dir(LivePath(dir, "p")), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(LivePath(dir, "p"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := s.DropLive("p"); err != nil || s.HasLive("p") {
		t.Fatalf("live.jpg kept: %v", err)
	}
	if err := s.DropLive("p"); err != nil {
		t.Fatalf("missing file: %v", err)
	}
	if err := s.DropLive("../p"); err != nil {
		t.Fatalf("unsafe id: %v", err)
	}
}

func TestRemoveStaleTemp(t *testing.T) {
	dir := t.TempDir()
	s := NewService(dir, nil, ctxFrameURL)
	keep := Path(dir, "p", 1)
	stale := []string{LivePath(dir, "p") + ".tmp", Path(dir, "q", 2) + ".tmp"}
	for _, p := range append(stale, keep) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	s.RemoveStaleTemp()
	for _, p := range stale {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s left: %v", p, err)
		}
	}
	if !s.Has("p", 1) {
		t.Error("thumbnail removed")
	}
}
