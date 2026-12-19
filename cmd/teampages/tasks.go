package main

import (
	"context"
	"log"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
)

func notifyAssignments(ctx context.Context, nt *notify.Service, ls *live.Store, pageID string, a live.Author, applied []live.Record) {
	touched := map[string]bool{}
	for _, r := range applied {
		if r.Coll == "cards" {
			touched[r.ID] = true
		}
	}
	if len(touched) == 0 || a.ID == 0 {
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
}
