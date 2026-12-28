package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"slices"
	"strconv"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func notifyAssignments(ctx context.Context, nt *notify.Service, ls *live.Store, pageID string, a live.Author, applied []live.Record) {
	touched := map[string]bool{}
	for _, r := range applied {
		if r.Coll == "cards" {
			touched[r.ID] = true
		}
	}
	if len(touched) == 0 {
		return
	}
	_, recs, err := ls.Snapshot(ctx, pageID)
	if err != nil {
		log.Printf("notify assign %s: %v", pageID, err)
		return
	}
	current := tasks.Assigned(recs)
	cards := make(map[string][]int64, len(touched))
	for id := range touched {
		cards[id] = current[id]
	}
	nt.TaskAssignees(ctx, pageID, a, cards)
}

func knowRepeated(ctx context.Context, nt *notify.Service, pageID string, applied []live.Record) {
	next := slices.DeleteFunc(slices.Clone(applied), func(r live.Record) bool {
		var c tasks.Card
		return r.Deleted || r.Coll != "cards" || json.Unmarshal(r.Data, &c) != nil || c.From == "" || c.Recur == nil
	})
	nt.CardsKnown(ctx, pageID, tasks.Assigned(next))
}

func remindDue(ctx context.Context, a app, now time.Time) {
	ids, err := a.pages.LivePageIDs(ctx, tasks.Kind.Name)
	if err != nil {
		log.Printf("list task boards: %v", err)
		return
	}
	for _, id := range ids {
		_, recs, err := a.live.Snapshot(ctx, id)
		if err != nil {
			log.Printf("due reminders %s: %v", id, err)
			continue
		}
		for _, d := range tasks.DueSoon(recs, now) {
			a.notifier.TaskDue(ctx, id, d.Card, d.Due, d.Assignees)
		}
	}
	due, err := a.docTasks.DueOn(ctx, now.AddDate(0, 0, 1))
	if err != nil {
		log.Printf("due reminders in documents: %v", err)
		return
	}
	for _, d := range due {
		a.notifier.DocTaskDue(ctx, d.Page, d.Block, d.Text, d.Due, d.Who)
	}
}

func indexDocTasks(ctx context.Context, a app) {
	n, err := a.docTasks.Fill(ctx)
	if err != nil {
		log.Printf("task index of documents, after %d: %v", n, err)
	} else if n > 0 {
		log.Printf("indexed the tasks of %d documents", n)
	}
}

func recurTasks(ctx context.Context, srv *live.Server, ps *pages.Service, pageID string, now time.Time) {
	prefix, n := "r"+rand.Text()[:10]+":", 0
	ids := func() string { n++; return prefix + strconv.Itoa(n) }
	today := now.Format(tasks.DateLayout)
	canView := func(uid int64) bool {
		_, err := ps.Access(ctx, uid, pageID)
		return !errors.Is(err, pages.ErrNotFound)
	}
	if _, err := srv.EditAsSystem(ctx, pageID, tasks.Kind.Name, tasks.MaxRecords, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return tasks.RecurOps(recs, ids, today, canView)
	}); err != nil {
		log.Printf("recurring tasks %s: %v", pageID, err)
	}
}

func recurAfter(srv *live.Server, ps *pages.Service, pageID string, applied []live.Record) {
	if mayRecur(applied) {
		go recurTasks(context.Background(), srv, ps, pageID, time.Now())
	}
}

func mayRecur(applied []live.Record) bool {
	return slices.ContainsFunc(applied, func(r live.Record) bool {
		if r.Deleted || r.Coll != "cards" {
			return !r.Deleted && r.Coll == "columns"
		}
		var c struct{ Recur *tasks.Recur }
		return json.Unmarshal(r.Data, &c) == nil && c.Recur != nil
	})
}
