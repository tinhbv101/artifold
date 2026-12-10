package search

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *fakeClock) set(d time.Duration) {
	c.mu.Lock()
	c.t = time.Unix(1_700_000_000, 0).Add(d)
	c.mu.Unlock()
}

type pageSrc struct {
	mu      sync.Mutex
	renders map[string]int
	pages   map[string][2]string // id -> title, body; missing means purged
}

func (s *pageSrc) render(_ context.Context, id string) (string, string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.renders[id]++
	p, ok := s.pages[id]
	return p[0], p[1], ok, nil
}

func newQueue(t *testing.T) (*Indexer, *Index, *pageSrc, *fakeClock) {
	ix := newIndex(t)
	src := &pageSrc{renders: map[string]int{}, pages: map[string][2]string{"a": {"Alpha", "first body"}, "b": {"Beta", "second"}}}
	c := &fakeClock{}
	c.set(0)
	return NewIndexer(ix, src.render, c.now), ix, src, c
}

func TestIndexerDedupes(t *testing.T) {
	q, ix, src, _ := newQueue(t)
	ctx := context.Background()
	q.Enqueue("a")
	q.Enqueue("a")
	q.Enqueue("b")
	q.step(ctx)
	if src.renders["a"] != 1 || src.renders["b"] != 1 {
		t.Fatalf("renders = %v", src.renders)
	}
	if got := ids(t, ix, "first"); len(got) != 1 || got[0] != "a" {
		t.Fatalf("search = %v", got)
	}
}

func TestIndexerLiveBurstOncePerWindow(t *testing.T) {
	q, _, src, c := newQueue(t)
	ctx := context.Background()
	for range 500 {
		q.EnqueueLive("a")
	}
	c.set(4900 * time.Millisecond)
	q.step(ctx)
	if src.renders["a"] != 0 {
		t.Fatalf("rendered before the window: %d", src.renders["a"])
	}
	c.set(5 * time.Second)
	if next, ok := q.step(ctx); ok {
		t.Fatalf("nothing should be pending, next = %v", next)
	}
	if src.renders["a"] != 1 {
		t.Fatalf("renders = %d, want 1", src.renders["a"])
	}
	// Continuous edits keep a fixed window from the first one, so they are never starved.
	for i := range 100 {
		c.set(5*time.Second + time.Duration(i+1)*time.Millisecond*50)
		q.EnqueueLive("a")
		q.step(ctx)
	}
	if src.renders["a"] != 1 {
		t.Fatalf("renders inside the second window = %d", src.renders["a"])
	}
	c.set(10*time.Second + 50*time.Millisecond)
	q.step(ctx)
	if src.renders["a"] != 2 {
		t.Fatalf("renders after the second window = %d, want 2", src.renders["a"])
	}
}

func TestIndexerImmediateBeatsDebounce(t *testing.T) {
	q, _, src, _ := newQueue(t)
	q.EnqueueLive("a")
	q.Enqueue("a")
	q.EnqueueLive("a") // must not push the due time back
	q.step(context.Background())
	if src.renders["a"] != 1 {
		t.Fatalf("renders = %d", src.renders["a"])
	}
}

func TestIndexerDeletesPurged(t *testing.T) {
	q, ix, src, _ := newQueue(t)
	ctx := context.Background()
	q.Enqueue("a")
	q.step(ctx)
	src.mu.Lock()
	delete(src.pages, "a")
	src.mu.Unlock()
	q.Enqueue("a")
	q.step(ctx)
	if ok, err := ix.Has(ctx, "a"); err != nil || ok {
		t.Fatalf("Has = %v, %v; want row gone", ok, err)
	}
}

func TestIndexerEnqueueNeverBlocks(t *testing.T) {
	ix := newIndex(t)
	release := make(chan struct{})
	var started atomic.Bool
	render := func(ctx context.Context, id string) (string, string, bool, error) {
		started.Store(true)
		<-release
		return "t", "b", true, nil
	}
	q := NewIndexer(ix, render, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { q.Run(ctx); close(done) }()
	q.Enqueue("a")
	for !started.Load() {
		time.Sleep(time.Millisecond)
	}
	t0 := time.Now()
	for range 10000 {
		q.EnqueueLive("b")
		q.Enqueue("c")
	}
	if d := time.Since(t0); d > time.Second {
		t.Errorf("enqueue blocked while rendering: %v", d)
	}
	close(release)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop on cancel")
	}
}
