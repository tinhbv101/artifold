package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"teampages/internal/ai"
	"teampages/internal/events"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func TestSendAutomationUsesOwnersSubscription(t *testing.T) {
	rc := newReceiver(t, 0)
	e := newEnv(t, rc.srv.Client(), ai.Guard{AllowPrivate: true})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	other := e.user(t, "other@example.com")
	p := e.page(t, owner, tasks.Kind.Name, "Bảng", "")
	out, secret, err := e.svc.CreateOutgoing(ctx, owner, p.ID, 0, rc.srv.URL+"/hook", []string{events.TaskMoved})
	if err != nil {
		t.Fatal(err)
	}
	ev := events.Event{Type: "automation", PageID: p.ID, ActorID: owner.ID, At: e.now, Data: map[string]any{"rule": "Quy tắc", "card_title": "A"}}
	if err := e.svc.SendAutomation(ctx, other.ID, out.ID, ev); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("other user's send: %v", err)
	}
	if err := e.svc.SendAutomation(ctx, owner.ID, out.ID, ev); err != nil {
		t.Fatal(err)
	}
	e.svc.sched.inFlight.Wait()
	hits := rc.got()
	if len(hits) != 1 || hits[0].header.Get(EventHeader) != "automation" {
		t.Fatalf("hits = %+v", hits)
	}
	if err := Verify([]byte(secret), hits[0].header.Get(SignatureHeader), hits[0].header.Get(TimestampHeader), hits[0].body, e.now); err != nil {
		t.Fatal(err)
	}
	var body struct{ Data map[string]any }
	if json.Unmarshal(hits[0].body, &body) != nil || body.Data["card_title"] != "A" {
		t.Errorf("body = %s", hits[0].body)
	}
}

func TestSendAutomationOnlyQueuesAndLogsTheOutcome(t *testing.T) {
	rc := newReceiver(t, 99)
	e := newEnv(t, rc.srv.Client(), ai.Guard{AllowPrivate: true})
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	p := e.page(t, owner, tasks.Kind.Name, "Bảng", "")
	out, _, err := e.svc.CreateOutgoing(ctx, owner, p.ID, 0, rc.srv.URL+"/hook", []string{events.TaskMoved})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SendAutomation(ctx, owner.ID, out.ID, events.Event{Type: "automation", PageID: p.ID, At: e.now}); err != nil {
		t.Fatalf("queueing failed: %v", err)
	}
	e.svc.sched.inFlight.Wait()
	log, _ := e.svc.Deliveries(ctx, owner.ID, "out", out.ID)
	if len(log) != 1 || log[0].OK || log[0].Attempts != attempts {
		t.Fatalf("log = %+v", log)
	}
}
