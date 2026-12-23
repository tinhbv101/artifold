// Package events is the in-process bus that page, form, review and task changes are published on.
package events

import (
	"sync"
	"time"
)

const (
	PageCreated   = "page.created"
	PageVersioned = "page.versioned"
	FormResponse  = "form.response"
	ReviewDecided = "review.decided"
	FormApproval  = "form.approval"
	TaskMoved     = "task.moved"
)

// Automation-only event types: outgoing webhooks cannot subscribe to them, so they stay out of Types.
const (
	TaskCreated     = "task.created"
	TaskAssigned    = "task.assigned"
	TaskDue         = "task.due"
	ReviewRequested = "review.requested"
)

// Types lists every event type in display order.
var Types = []string{PageCreated, PageVersioned, FormResponse, FormApproval, ReviewDecided, TaskMoved}

// Event is one change; Data holds only ids, titles and short codes, never page content.
type Event struct {
	Type    string
	PageID  string
	ActorID int64
	Source  string
	At      time.Time
	Data    map[string]any
}

// Bus fans events out to subscribers; the zero value is ready and a nil Bus drops events.
type Bus struct {
	mu   sync.RWMutex
	next int
	subs map[int]func(Event)
}

// Subscribe registers fn and returns a func that removes it. fn runs on the publisher's goroutine, sometimes
// under a live write lock, so it must not block or touch the database: hand the event to a queue instead.
func (b *Bus) Subscribe(fn func(Event)) (cancel func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs == nil {
		b.subs = map[int]func(Event){}
	}
	id := b.next
	b.next++
	b.subs[id] = fn
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.subs, id)
	}
}

// Publish hands ev to every subscriber, stamping At with the current time when it is zero.
func (b *Bus) Publish(ev Event) {
	if b == nil {
		return
	}
	if ev.At.IsZero() {
		ev.At = time.Now()
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, fn := range b.subs {
		fn(ev)
	}
}
