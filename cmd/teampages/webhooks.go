package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/calfeed"
	"teampages/internal/config"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
	"teampages/internal/webhooks"
)

func newHooks(cfg config.Config, d *sql.DB, ps *pages.Service, ls *live.Server, store *live.Store, users *auth.Store, sealer webhooks.Sealer, bus *events.Bus, meets *teamevents.Service) (*webhooks.Service, *calfeed.Service) {
	hooks := webhooks.New(webhooks.Deps{DB: d, Pages: ps, Live: ls, Users: users, Sealer: sealer, Guard: outboundGuard(cfg),
		AppOrigin: cfg.AppOrigin, Now: time.Now})
	bus.Subscribe(hooks.Publish)
	cal := calfeed.New(calfeed.Deps{DB: d, Pages: ps, Events: meets, Snapshot: store.Snapshot, AppOrigin: cfg.AppOrigin, Now: time.Now})
	return hooks, cal
}

// outboundGuard is the SSRF guard of outgoing webhooks and forge calls: TP_AI_ALLOW_PRIVATE never widens it.
func outboundGuard(cfg config.Config) ai.Guard {
	return ai.Guard{AllowPrivate: cfg.WebhooksAllowPrivate, KeepLocalBlocked: true}
}

// auditEvents records audit entries and publishes page creation and new versions on the bus, but not the pages made while copying one.
func auditEvents(bus *events.Bus, record func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)) func(context.Context, int64, string, string, map[string]any) {
	return func(ctx context.Context, actorID int64, action, pageID string, details map[string]any) {
		record(ctx, actorID, action, pageID, details)
		if pages.Copying(ctx) {
			return
		}
		switch action {
		case "create":
			bus.Publish(events.Event{Type: events.PageCreated, PageID: pageID, ActorID: actorID, Data: map[string]any{"version": 1}})
		case "publish":
			bus.Publish(events.Event{Type: events.PageVersioned, PageID: pageID, ActorID: actorID, Data: map[string]any{"version": details["version"]}})
		}
	}
}

func reviewEvent(bus *events.Bus, ev pages.ReviewEvent) {
	switch ev.Kind {
	case pages.ReviewEventDecision:
		bus.Publish(events.Event{Type: events.ReviewDecided, PageID: ev.PageID, ActorID: ev.Actor.ID, Data: map[string]any{"decision": ev.Decision}})
	case pages.ReviewEventRequest:
		bus.Publish(events.Event{Type: events.ReviewRequested, PageID: ev.PageID, ActorID: ev.Actor.ID, Data: map[string]any{"round": ev.Round}})
	}
}

var approvalKinds = map[string]string{form.EventAsked: notify.KindApproval, form.EventClosed: notify.KindApprovalResult, form.EventStuck: notify.KindApprovalStuck}

// approvalEvent publishes form.approval once a request ends; answers and notes never leave the server.
func approvalEvent(bus *events.Bus, ev form.ApprovalEvent) {
	if ev.Kind == form.EventClosed {
		bus.Publish(events.Event{Type: events.FormApproval, PageID: ev.PageID, ActorID: ev.Actor, Data: map[string]any{"request": ev.Request, "decision": ev.Status}})
	}
}

// formEvents publishes form.response after each stored response; answers never leave the server.
func formEvents(bus *events.Bus, submit live.FormSubmit) live.FormSubmit {
	return func(ctx context.Context, pageID string, by live.Submitter, answers map[string]json.RawMessage) (int, any) {
		status, body := submit(ctx, pageID, by, answers)
		if status == http.StatusCreated {
			bus.Publish(events.Event{Type: events.FormResponse, PageID: pageID, ActorID: by.UserID, Data: map[string]any{"public": by.Public}})
		}
		return status, body
	}
}
