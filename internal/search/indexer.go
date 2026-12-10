package search

import (
	"context"
	"log"
	"sync"
	"time"
)

// LiveDebounce is the fixed window from a page's first unindexed live edit to its reindex.
const LiveDebounce = 5 * time.Second

// Render returns a page's title and text; found is false once the page is purged.
type Render func(ctx context.Context, pageID string) (title, body string, found bool, err error)

// Indexer reindexes queued pages in one background worker, so requests never wait on indexing.
type Indexer struct {
	ix     *Index
	render Render
	now    func() time.Time
	mu     sync.Mutex
	due    map[string]time.Time
	wake   chan struct{}
}

func NewIndexer(ix *Index, render Render, now func() time.Time) *Indexer {
	return &Indexer{ix: ix, render: render, now: now, due: map[string]time.Time{}, wake: make(chan struct{}, 1)}
}

// Enqueue reindexes the page as soon as the worker is free.
func (q *Indexer) Enqueue(pageID string) { q.add(pageID, 0) }

// EnqueueLive reindexes the page at most once per LiveDebounce; it is cheap enough to call under a writer's lock.
func (q *Indexer) EnqueueLive(pageID string) { q.add(pageID, LiveDebounce) }

func (q *Indexer) add(pageID string, delay time.Duration) {
	at := q.now().Add(delay)
	q.mu.Lock()
	// An earlier due time wins, so a burst of edits cannot keep postponing the reindex.
	if cur, ok := q.due[pageID]; !ok || at.Before(cur) {
		q.due[pageID] = at
	}
	q.mu.Unlock()
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

// Run works the queue until ctx ends.
func (q *Indexer) Run(ctx context.Context) {
	for {
		next, ok := q.step(ctx)
		var timer *time.Timer
		var fire <-chan time.Time
		if ok {
			timer = time.NewTimer(next.Sub(q.now()))
			fire = timer.C
		}
		select {
		case <-ctx.Done():
		case <-q.wake:
		case <-fire:
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// step indexes every page due now and returns the earliest remaining due time.
func (q *Indexer) step(ctx context.Context) (time.Time, bool) {
	now := q.now()
	var ready []string
	q.mu.Lock()
	for id, at := range q.due {
		if !at.After(now) {
			ready = append(ready, id)
			delete(q.due, id)
		}
	}
	q.mu.Unlock()
	for _, id := range ready {
		if ctx.Err() != nil {
			return time.Time{}, false
		}
		if err := q.index(ctx, id); err != nil && ctx.Err() == nil {
			log.Printf("search: index %s: %v", id, err)
		}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	var next time.Time
	for _, at := range q.due {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return next, !next.IsZero()
}

func (q *Indexer) index(ctx context.Context, id string) error {
	title, body, found, err := q.render(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return q.ix.Delete(ctx, id)
	}
	return q.ix.Put(ctx, id, title, body)
}
