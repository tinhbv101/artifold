package push

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestQuickActionTargets(t *testing.T) {
	for _, tc := range []struct {
		kind, ref string
		round     int
		card      string
	}{
		{notify.KindReviewRequest, "r3", 3, ""},
		{notify.KindReviewRequest, "rx", 0, ""},
		{notify.KindReviewDecision, "r3", 0, ""},
		{notify.KindAssign, "kc1:a", 0, "c1:a"},
		{notify.KindDue, "kc9", 0, "c9"},
		{notify.KindDue, "c9", 0, ""},
		{"comment", "k7", 0, ""},
	} {
		round, card := quickTargets(tc.kind, tc.ref)
		if round != tc.round || card != tc.card {
			t.Errorf("%s %q = %d %q, want %d %q", tc.kind, tc.ref, round, card, tc.round, tc.card)
		}
	}
}

var reviewMsg = Message{Title: "Kế hoạch", Body: "Alice nhờ bạn duyệt trang", PageID: "pg1", Ref: "r2", Collapse: "pg1", Badge: 1,
	Kind: notify.KindReviewRequest, Round: 2}
var cardMsg = Message{Title: "Bảng", Body: "Alice giao việc cho bạn", PageID: "pg2", Ref: "kc1", Collapse: "pg2", Badge: 1,
	Kind: notify.KindAssign, Card: "c1"}

func TestFCMQuickActionsAreDataOnly(t *testing.T) {
	f := newFakeFCM(t)
	s := f.sender(t, time.Now)
	dev := Device{ID: 1, Platform: "fcm", Token: "fcm-token-1"}
	for _, tc := range []struct {
		m    Message
		want string
	}{
		{reviewMsg, `{"android":{"priority":"HIGH"},"data":{"body":"Alice nhờ bạn duyệt trang","kind":"review_request","page_id":"pg1","ref":"r2","round":"2","title":"Kế hoạch"},"token":"fcm-token-1"}`},
		{cardMsg, `{"android":{"priority":"HIGH"},"data":{"body":"Alice giao việc cho bạn","card":"c1","kind":"assign","page_id":"pg2","ref":"kc1","title":"Bảng"},"token":"fcm-token-1"}`},
		{Message{Title: "T", Body: "B", PageID: "pg3", Ref: "c7", Collapse: "pg3", Kind: "comment"},
			`{"android":{"notification":{"tag":"pg3"}},"data":{"kind":"comment","page_id":"pg3","ref":"c7"},"notification":{"body":"B","title":"T"},"token":"fcm-token-1"}`},
	} {
		if err := s.Send(context.Background(), dev, tc.m); err != nil {
			t.Fatal(err)
		}
		f.mu.Lock()
		b, _ := json.Marshal(f.lastMsg)
		f.mu.Unlock()
		if string(b) != tc.want {
			t.Errorf("message = %s\nwant      %s", b, tc.want)
		}
	}
}

func TestAPNsQuickActionCategory(t *testing.T) {
	f := newFakeAPNs(t)
	s := f.sender(t, time.Now)
	for i, m := range []Message{reviewMsg, cardMsg} {
		if err := s.Send(context.Background(), Device{Platform: "apns", Token: "aabbcc"}, m); err != nil {
			t.Fatal(err)
		}
		var body map[string]any
		if err := json.Unmarshal([]byte(f.snapshot()[i].body), &body); err != nil {
			t.Fatal(err)
		}
		b, _ := json.Marshal(body)
		want := []string{
			`{"aps":{"alert":{"body":"Alice nhờ bạn duyệt trang","title":"Kế hoạch"},"badge":1,"category":"REVIEW_REQUEST","sound":"default"},"kind":"review_request","page_id":"pg1","ref":"r2","round":2}`,
			`{"aps":{"alert":{"body":"Alice giao việc cho bạn","title":"Bảng"},"badge":1,"category":"TASK","sound":"default"},"card":"c1","kind":"assign","page_id":"pg2","ref":"kc1"}`,
		}[i]
		if string(b) != want {
			t.Errorf("body = %s\nwant   %s", b, want)
		}
	}
}

func TestMarkDoneOnlyForEditors(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	w, _, _ := newWorker(t, f, &recSender{})
	note := notify.Note{UserID: f.bob.ID, ActorID: f.alice.ID, Kind: notify.KindAssign, PageID: f.page.ID, Ref: "kc1"}
	m, ok, err := w.message(ctx, note)
	if err != nil || !ok || m.Card != "" || m.Kind != notify.KindAssign {
		t.Fatalf("viewer message = %+v %v %v", m, ok, err)
	}
	if err := f.ps.SetShare(ctx, f.alice, f.page.ID, f.bob.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if m, _, _ = w.message(ctx, note); m.Card != "c1" {
		t.Fatalf("editor message = %+v", m)
	}
}
