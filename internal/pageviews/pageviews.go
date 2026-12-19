// Package pageviews records who viewed a page on which day and how often its public link was opened.
package pageviews

import (
	"context"
	"database/sql"
	"log"
	"sync"
	"time"
)

const (
	Retention    = 180 * 24 * time.Hour
	StatsDays    = 30
	FlushEvery   = 5 * time.Second
	maxPending   = 10000
	flushTimeout = 10 * time.Second
	dayLayout    = time.DateOnly
)

type userKey struct {
	page string
	user int64
	day  string
}

type publicKey struct{ page, day string }

// Recorder buffers views in memory and writes them in one transaction per flush; a full buffer drops new views.
type Recorder struct {
	db       *sql.DB
	now      func() time.Time
	max      int
	onDrop   func()
	onResult func(error)

	mu     sync.Mutex
	users  map[userKey]int64
	public map[publicKey]int
}

func New(db *sql.DB, now func() time.Time) *Recorder {
	return &Recorder{db: db, now: now, max: maxPending, users: map[userKey]int64{}, public: map[publicKey]int{}}
}

// OnDrop registers fn to run once per view dropped because the buffer is full; set before use.
func (r *Recorder) OnDrop(fn func()) { r.onDrop = fn }

// OnResult registers fn to get each non-empty flush's outcome; set before use.
func (r *Recorder) OnResult(fn func(error)) { r.onResult = fn }

func (r *Recorder) day(t time.Time) string { return t.UTC().Format(dayLayout) }

func (r *Recorder) full() bool { return len(r.users)+len(r.public) >= r.max }

func (r *Recorder) dropped() {
	if r.onDrop != nil {
		r.onDrop()
	}
}

// Signed notes that a member viewed a page; repeat views on one day keep one row with the latest time.
func (r *Recorder) Signed(pageID string, userID int64) {
	now := r.now()
	k := userKey{pageID, userID, r.day(now)}
	r.mu.Lock()
	_, seen := r.users[k]
	ok := seen || !r.full()
	if ok {
		r.users[k] = now.Unix()
	}
	r.mu.Unlock()
	if !ok {
		r.dropped()
	}
}

// Public counts one anonymous view through the page's public link.
func (r *Recorder) Public(pageID string) {
	k := publicKey{pageID, r.day(r.now())}
	r.mu.Lock()
	_, seen := r.public[k]
	ok := seen || !r.full()
	if ok {
		r.public[k]++
	}
	r.mu.Unlock()
	if !ok {
		r.dropped()
	}
}

// Flush writes the buffered views; rows for pages deleted meanwhile are skipped.
func (r *Recorder) Flush(ctx context.Context) error {
	r.mu.Lock()
	users, public := r.users, r.public
	r.users, r.public = map[userKey]int64{}, map[publicKey]int{}
	r.mu.Unlock()
	if len(users)+len(public) == 0 {
		return nil
	}
	err := r.write(ctx, users, public)
	if r.onResult != nil {
		r.onResult(err)
	}
	return err
}

func (r *Recorder) write(ctx context.Context, users map[userKey]int64, public map[publicKey]int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for k, at := range users {
		if _, err := tx.ExecContext(ctx, `INSERT INTO page_views_user(page_id, user_id, day, at)
			SELECT ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM pages WHERE id = ?) AND EXISTS (SELECT 1 FROM users WHERE id = ?)
			ON CONFLICT (page_id, user_id, day) DO UPDATE SET at = max(at, excluded.at)`,
			k.page, k.user, k.day, at, k.page, k.user); err != nil {
			return err
		}
	}
	for k, n := range public {
		if _, err := tx.ExecContext(ctx, `INSERT INTO page_views_public(page_id, day, count)
			SELECT ?, ?, ? WHERE EXISTS (SELECT 1 FROM pages WHERE id = ?)
			ON CONFLICT (page_id, day) DO UPDATE SET count = count + excluded.count`,
			k.page, k.day, n, k.page); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Run flushes every interval until ctx ends, then once more so a clean shutdown keeps the last views.
func (r *Recorder) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			fctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), flushTimeout)
			defer cancel()
			if err := r.Flush(fctx); err != nil {
				log.Printf("page views: final flush: %v", err)
			}
			return
		case <-t.C:
			if err := r.Flush(ctx); err != nil && ctx.Err() == nil {
				log.Printf("page views: %v", err)
			}
		}
	}
}

// Purge drops views older than Retention before now.
func (r *Recorder) Purge(ctx context.Context, now time.Time) error {
	cut := r.day(now.Add(-Retention))
	if _, err := r.db.ExecContext(ctx, `DELETE FROM page_views_user WHERE day < ?`, cut); err != nil {
		return err
	}
	_, err := r.db.ExecContext(ctx, `DELETE FROM page_views_public WHERE day < ?`, cut)
	return err
}
