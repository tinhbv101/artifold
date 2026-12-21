package events

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"

	"teampages/internal/live"
)

const movesQueue = 1000

type commit struct {
	page    string
	actor   int64
	source  string
	applied []live.Record
}

type board struct {
	cards     map[string]string
	assignees map[string][]int64
	columns   map[string]string
}

// Moves turns task board commits into task.moved, task.created and task.assigned events. It remembers each card's column, seeded from
// the store at startup (Seed); a board it never loaded is read on its first commit, which then only fills that memory.
type Moves struct {
	bus      *Bus
	snapshot func(ctx context.Context, pageID string) (int64, []live.Record, error)
	queue    chan commit
	boards   map[string]*board
}

func NewMoves(bus *Bus, snapshot func(ctx context.Context, pageID string) (int64, []live.Record, error)) *Moves {
	return &Moves{bus: bus, snapshot: snapshot, queue: make(chan commit, movesQueue), boards: map[string]*board{}}
}

// Committed queues a task board commit; it never blocks, so it is safe under the live write lock.
func (m *Moves) Committed(pageID string, a live.Author, applied []live.Record) {
	for _, r := range applied {
		if r.Coll == "cards" || r.Coll == "columns" {
			select {
			case m.queue <- commit{pageID, a.ID, a.Source, applied}:
			default:
				log.Printf("task moves: queue full, dropped a commit on %s", pageID)
			}
			return
		}
	}
}

// Run handles queued commits in order until ctx ends.
func (m *Moves) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case c := <-m.queue:
			m.process(ctx, c)
		}
	}
}

type cardFields struct {
	Column    string  `json:"column"`
	Title     string  `json:"title"`
	Assignees []int64 `json:"assignees"`
}

type change struct {
	cardFields
	prev           string
	seen, moved    bool
	addedAssignees []int64
}

func (b *board) apply(r live.Record) change {
	var c change
	switch {
	case r.Coll == "columns" && !r.Deleted:
		if json.Unmarshal(r.Data, &c.cardFields) == nil {
			b.columns[r.ID] = c.Title
		}
	case r.Coll == "cards" && r.Deleted:
		delete(b.cards, r.ID)
		delete(b.assignees, r.ID)
	case r.Coll == "cards" && json.Unmarshal(r.Data, &c.cardFields) == nil:
		c.prev, c.seen = b.cards[r.ID]
		c.moved = c.seen && c.prev != c.Column
		if c.seen {
			for _, id := range c.Assignees {
				if !slices.Contains(b.assignees[r.ID], id) {
					c.addedAssignees = append(c.addedAssignees, id)
				}
			}
		}
		b.cards[r.ID], b.assignees[r.ID] = c.Column, c.Assignees
	}
	return c
}

// Seed loads the given boards' cards from the store before Run, so the first commit on each after a restart is reported;
// a board that fails to load is logged and loads on its first commit instead.
func (m *Moves) Seed(ctx context.Context, pageIDs []string) error {
	var errs []error
	for _, id := range pageIDs {
		if err := m.load(ctx, id); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", id, err))
		}
	}
	return errors.Join(errs...)
}

func (m *Moves) load(ctx context.Context, pageID string) error {
	_, recs, err := m.snapshot(ctx, pageID)
	if err != nil {
		return err
	}
	b := &board{cards: map[string]string{}, assignees: map[string][]int64{}, columns: map[string]string{}}
	for _, r := range recs {
		b.apply(r)
	}
	m.boards[pageID] = b
	return nil
}

func (m *Moves) process(ctx context.Context, c commit) {
	b, ok := m.boards[c.page]
	if !ok {
		if err := m.load(ctx, c.page); err != nil {
			log.Printf("task moves %s: %v", c.page, err)
		}
		return
	}
	for _, r := range c.applied {
		if r.Coll == "columns" {
			b.apply(r)
		}
	}
	for _, r := range c.applied {
		if r.Coll != "cards" {
			continue
		}
		ch := b.apply(r)
		publish := func(typ string, data map[string]any) {
			data["card_id"], data["card_title"] = r.ID, ch.Title
			m.bus.Publish(Event{Type: typ, PageID: c.page, ActorID: c.actor, Source: c.source, Data: data})
		}
		switch {
		case r.Deleted:
		case !ch.seen:
			publish(TaskCreated, map[string]any{"column": ch.Column, "column_title": b.columns[ch.Column]})
		case ch.moved:
			publish(TaskMoved, map[string]any{"from_column": ch.prev, "from_column_title": b.columns[ch.prev],
				"to_column": ch.Column, "to_column_title": b.columns[ch.Column]})
		}
		if len(ch.addedAssignees) > 0 {
			publish(TaskAssigned, map[string]any{"assignees": ch.addedAssignees, "column": ch.Column, "column_title": b.columns[ch.Column]})
		}
	}
}
