package main

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestEventSources(t *testing.T) {
	bus := &events.Bus{}
	var got []events.Event
	bus.Subscribe(func(ev events.Event) { got = append(got, ev) })
	recorded := 0
	audit := auditEvents(bus, func(context.Context, int64, string, string, map[string]any) { recorded++ })
	ctx := context.Background()
	audit(ctx, 1, "create", "p1", map[string]any{"title": "x"})
	audit(ctx, 1, "publish", "p1", map[string]any{"version": 2})
	audit(ctx, 1, "rename", "p1", nil)
	reviewEvent(bus, pages.ReviewEvent{PageID: "p1", Actor: auth.User{ID: 2}, Kind: pages.ReviewEventRequest})
	reviewEvent(bus, pages.ReviewEvent{PageID: "p1", Actor: auth.User{ID: 2}, Kind: pages.ReviewEventDecision, Decision: "approved"})
	var answered []string
	submit := formEvents(bus, func(_ context.Context, id string, _ live.Submitter, a map[string]json.RawMessage) (int, any) {
		if a == nil {
			return http.StatusBadRequest, nil
		}
		return http.StatusCreated, nil
	}, func(id string, actor int64, a map[string]json.RawMessage) {
		answered = append(answered, id+":"+string(a["a"]))
	})
	submit(ctx, "f1", live.Submitter{UserID: 3}, nil)
	submit(ctx, "f1", live.Submitter{UserID: 3}, map[string]json.RawMessage{"a": []byte(`"secret answer"`)})
	if len(answered) != 1 || answered[0] != `f1:"secret answer"` {
		t.Errorf("answers handed to automations = %v", answered)
	}
	if recorded != 3 {
		t.Errorf("audit recorded %d", recorded)
	}
	want := []string{events.PageCreated, events.PageVersioned, events.ReviewRequested, events.ReviewDecided, events.FormResponse}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, ev := range got {
		if ev.Type != want[i] || ev.At.IsZero() {
			t.Errorf("event %d = %+v", i, ev)
		}
	}
	if got[1].Data["version"] != 2 || got[3].Data["decision"] != "approved" || got[4].ActorID != 3 {
		t.Errorf("data = %+v", got)
	}
	if b, _ := json.Marshal(got[4].Data); string(b) != `{"public":false}` {
		t.Errorf("form event carries %s", b)
	}
}

func TestOutboundGuardIgnoresTheAIFlag(t *testing.T) {
	if g := outboundGuard(config.Config{AIAllowPrivate: true}); g.AllowPrivate || !g.KeepLocalBlocked {
		t.Errorf("AI flag widened webhooks: %+v", g)
	}
	if g := outboundGuard(config.Config{WebhooksAllowPrivate: true}); !g.AllowPrivate || !g.KeepLocalBlocked {
		t.Errorf("webhook flag: %+v", g)
	}
}
