package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	presenceEvery = 125 * time.Millisecond
	dragTime      = 3 * time.Second
	boardPause    = 9 * time.Second
	typeEvery     = 400 * time.Millisecond
	typeTime      = 5 * time.Second
	docPause      = 10 * time.Second
	sheetPause    = 4 * time.Second
	taskPause     = 6 * time.Second
	exportEvery   = 15 * time.Second
	readPause     = 5 * time.Second
	refetchDelay  = 150 * time.Millisecond
	rejoinDelay   = time.Second
	maxDashboard  = 10
	sheetFirstRow = 2
)

type role func(ctx context.Context, m *member) error

type cast func(i, n int) role

var scenarios = map[string]cast{
	"board":     func(int, int) role { return whiteboard },
	"sheet":     func(i, _ int) role { return spreadsheet(i == 0) },
	"doc":       func(int, int) role { return document },
	"browse":    func(int, int) role { return browse },
	"dashboard": dashboardCast,
	"mix":       mixCast,
}

func scenarioNames() []string { return slices.Sorted(maps.Keys(scenarios)) }

func dashboardCast(i, n int) role {
	if i < min(maxDashboard, max(1, n/5)) {
		return spreadsheet(false)
	}
	return watchDashboard
}

func mixCast(i, _ int) role {
	switch k := i % 20; {
	case k < 6:
		return whiteboard
	case k < 10:
		return spreadsheet(i == 6)
	case k < 13:
		return document
	case k < 18:
		return browse
	case k == 18:
		return watchDashboard
	}
	return taskBoard
}

func simulate(ctx context.Context, s *site, rec *recorder, d dataset, accounts []account, pick cast, o options) {
	ctx, cancel := context.WithTimeout(ctx, o.ramp+o.length)
	defer cancel()
	time.AfterFunc(o.ramp, func() { rec.record(true) })
	var wg sync.WaitGroup
	for i, a := range accounts {
		m := &member{site: s, rec: rec, account: a, index: i, data: d}
		play := pick(i, len(accounts))
		wg.Go(func() {
			sleep(ctx, o.ramp*time.Duration(i)/time.Duration(len(accounts)))
			for ctx.Err() == nil {
				if err := play(ctx, m); err != nil && ctx.Err() == nil {
					rec.fail("member restarted", err)
					sleep(ctx, rejoinDelay)
				}
			}
		})
	}
	wg.Wait()
}

func pause(mean time.Duration) time.Duration {
	return mean/2 + rand.N(mean)
}

func (m *member) at(ctx context.Context, op string, scheduled time.Time, do func() error) {
	behind := time.Until(scheduled) < 0
	if !sleep(ctx, time.Until(scheduled)) {
		return
	}
	if !behind {
		m.rec.add("load generator lag", time.Since(scheduled))
	}
	if op != "" {
		m.rec.since(ctx, op, scheduled, do)
	}
}

func (m *member) every(ctx context.Context, op string, gap, length time.Duration, do func(scheduled time.Time) error) {
	start := time.Now()
	for next := start.Add(rand.N(gap)); next.Sub(start) < length && ctx.Err() == nil; next = next.Add(gap) {
		m.at(ctx, op, next, func() error { return do(next) })
	}
}

func whiteboard(ctx context.Context, m *member) error {
	c, err := m.open(ctx, m.data.Board)
	if err != nil {
		return err
	}
	defer c.close()
	note := fmt.Sprint("n", m.index)
	for ctx.Err() == nil {
		sleep(ctx, pause(boardPause))
		var wg sync.WaitGroup
		wg.Go(func() {
			m.every(ctx, "move cursor", presenceEvery, dragTime, func(at time.Time) error { return c.presence(ctx, at, note) })
		})
		wg.Go(func() {
			m.every(ctx, "edit board", time.Second, dragTime, func(at time.Time) error {
				return c.send(ctx, op{Op: "patch", Coll: "elements", ID: note, Fields: map[string]any{
					"x": rand.IntN(5000), "y": rand.IntN(3000), "text": "Ý kiến " + m.mark(at)}})
			})
		})
		wg.Wait()
	}
	return nil
}

func document(ctx context.Context, m *member) error {
	c, err := m.open(ctx, m.data.Doc)
	if err != nil {
		return err
	}
	defer c.close()
	blocks := idsOf(c.snapshot, "blocks")
	if len(blocks) <= m.index+1 {
		return errors.New("the document is too short")
	}
	block, text := blocks[m.index+1], phrase(m.index, 45)
	for ctx.Err() == nil {
		sleep(ctx, pause(docPause))
		m.rec.timed(ctx, "move cursor", func() error { return c.presence(ctx, time.Now(), block) })
		m.every(ctx, "edit document", typeEvery, typeTime, func(at time.Time) error {
			return c.send(ctx, op{Op: "patch", Coll: "blocks", ID: block, Fields: map[string]any{
				"runs": []map[string]string{{"t": text + " " + m.mark(at)}}}})
		})
	}
	return nil
}

func idsOf(snapshot []record, coll string) []string {
	var out []string
	for _, r := range snapshot {
		if r.Coll == coll {
			out = append(out, r.ID)
		}
	}
	slices.Sort(out)
	return out
}

type cells struct {
	row, amount, note string
}

func byPlace(snapshot []record, coll string) []string {
	at := map[string]string{}
	for _, r := range snapshot {
		var p struct{ At string }
		if r.Coll == coll && json.Unmarshal(r.Data, &p) == nil {
			at[r.ID] = p.At
		}
	}
	return slices.SortedFunc(maps.Keys(at), func(a, b string) int { return strings.Compare(at[a], at[b]) })
}

func ownCells(snapshot []record, index int) (cells, error) {
	rows, cols := byPlace(snapshot, "rows"), byPlace(snapshot, "cols")
	if len(rows) < sheetFirstRow+index || len(cols) < 6 {
		return cells{}, errors.New("the sheet is too small")
	}
	return cells{rows[sheetFirstRow-1+index], cols[1], cols[5]}, nil
}

func spreadsheet(exports bool) role {
	return func(ctx context.Context, m *member) error {
		c, err := m.open(ctx, m.data.Sheet)
		if err != nil {
			return err
		}
		defer c.close()
		own, err := ownCells(c.snapshot, m.index)
		if err != nil {
			return err
		}
		if exports {
			var wg sync.WaitGroup
			defer wg.Wait()
			wg.Go(func() {
				for sleep(ctx, exportEvery) {
					m.rec.timed(ctx, "export sheet", func() error {
						_, err := m.site.web(ctx, m.account, "/a/"+m.data.Sheet+"/export.xlsx", nil)
						return err
					})
				}
			})
		}
		for ctx.Err() == nil {
			next := time.Now().Add(pause(sheetPause))
			m.at(ctx, "move cursor", next, func() error { return c.presence(ctx, next, own.row) })
			m.at(ctx, "edit sheet", next, func() error {
				return c.send(ctx, op{Op: "patch", Coll: "rows", ID: own.row, Fields: map[string]any{
					own.amount: map[string]any{"in": rand.IntN(100)}, own.note: map[string]any{"in": m.mark(next)}}})
			})
		}
		return nil
	}
}

func taskBoard(ctx context.Context, m *member) error {
	c, err := m.open(ctx, m.data.Tasks)
	if err != nil {
		return err
	}
	defer c.close()
	card := fmt.Sprint("card", m.index+1)
	for ctx.Err() == nil {
		next := time.Now().Add(pause(taskPause))
		m.at(ctx, "edit task", next, func() error {
			return c.send(ctx, op{Op: "patch", Coll: "cards", ID: card, Fields: map[string]any{"title": "Việc " + m.mark(next)}})
		})
	}
	return nil
}

func watchDashboard(ctx context.Context, m *member) error {
	c, err := m.open(ctx, m.data.Dashboard)
	if err != nil {
		return err
	}
	defer c.close()
	refresh := make(chan struct{}, 1)
	c.mu.Lock()
	c.onRefresh = func() {
		select {
		case refresh <- struct{}{}:
		default:
		}
	}
	c.mu.Unlock()
	var shown time.Time
	for ctx.Err() == nil {
		m.rec.timed(ctx, "compute dashboard", func() error {
			b, err := c.computed(ctx)
			if err != nil {
				return err
			}
			if at, _, ok := lastMark(b); ok && at.After(shown) {
				if !shown.IsZero() {
					m.rec.add("edit reaches dashboard", time.Since(at))
				}
				shown = at
			}
			return nil
		})
		select {
		case <-ctx.Done():
		case <-refresh:
			sleep(ctx, refetchDelay)
		}
	}
	return nil
}

func browse(ctx context.Context, m *member) error {
	get := func(op, path string, header map[string]string) {
		m.at(ctx, op, time.Now().Add(pause(readPause)), func() error {
			_, err := m.site.web(ctx, m.account, path, header)
			return err
		})
	}
	htmx, fetched := map[string]string{"HX-Request": "true"}, map[string]string{"X-Requested-With": "fetch"}
	for ctx.Err() == nil {
		get("list pages", "/?tab=team", nil)
		if rand.IntN(3) == 0 {
			get("page tree", "/tree", fetched)
		}
		query := url.QueryEscape(phrase(rand.IntN(1000), 2))
		get("search", "/?tab=team&q="+query, htmx)
		get("quick search", "/quick?q="+url.QueryEscape(words[rand.IntN(len(words))]), fetched)
		sleep(ctx, pause(readPause))
		if ctx.Err() == nil {
			m.visit(ctx)
		}
	}
	return nil
}

func (m *member) visit(ctx context.Context) {
	public := m.data.Plain[chainPages+sharedPages:]
	page := public[rand.IntN(len(public))]
	if rand.IntN(4) == 0 {
		page = m.data.Doc
	}
	if page != m.data.Doc {
		m.openPage(ctx, page)
		return
	}
	c, err := m.open(ctx, page)
	if err != nil {
		if ctx.Err() == nil {
			m.rec.fail("open document", err)
		}
		return
	}
	sleep(ctx, pause(readPause))
	c.close()
}
