package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
	"teampages/internal/notify"
	"teampages/internal/teamevents"
)

func TestMCP_Events(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	bob, keyB := e.user(t, "b@example.com")
	_, keyC := e.user(t, "c@example.com")
	a, b, c := e.session(t, keyA), e.session(t, keyB), e.session(t, keyC)
	day := time.Now().UTC().AddDate(0, 0, 7)
	date, next := day.Format(time.DateOnly), day.AddDate(0, 0, 1).Format(time.DateOnly)
	title, start, end, zone, private := "Họp", date+"T09:00", date+"T10:00", "Asia/Ho_Chi_Minh", true
	var out teamevents.Listing
	mustCall(t, a, "event_write", EventWriteIn{Body: teamevents.Body{Title: &title, Start: &start, End: &end, Timezone: &zone, Private: &private,
		People: &[]string{"b@example.com"}, Repeat: &teamevents.Repeat{Every: "daily", Times: 2}}}, &out)
	if len(out.Items) != 1 || out.Items[0].Title != title || len(out.Items[0].People) != 2 {
		t.Fatalf("added = %+v", out)
	}
	id := out.Items[0].ID
	list := EventsIn{From: date, To: next, Timezone: zone}
	for i, who := range []*mcp.ClientSession{a, b, c} {
		out = teamevents.Listing{}
		mustCall(t, who, "events", list, &out)
		if want := []int{2, 2, 0}[i]; len(out.Items) != want || out.Partial {
			t.Errorf("session %d reads %+v", i, out)
		}
	}
	mustCall(t, b, "event_write", EventWriteIn{ID: id, Answer: "maybe"}, &out)
	if out.Items[0].Answer != "maybe" {
		t.Errorf("answered = %+v", out)
	}
	if msg := call(t, b, "event_write", EventWriteIn{ID: id, Day: date, Scope: "one", Cancel: true}, nil); !strings.Contains(msg, "author") {
		t.Errorf("an invited person cancels: %q", msg)
	}
	for _, tool := range []struct {
		name     string
		in, none any
	}{
		{"events", EventsIn{ID: id}, EventsIn{ID: "NOPE"}}, {"event_write", EventWriteIn{ID: id, Answer: "yes"}, EventWriteIn{ID: "NOPE", Answer: "yes"}},
		{"event_write", EventWriteIn{ID: id, Cancel: true}, EventWriteIn{ID: "NOPE", Cancel: true}},
	} {
		if hidden, none := call(t, c, tool.name, tool.in, nil), call(t, c, tool.name, tool.none, nil); hidden == "" || hidden != none {
			t.Errorf("%s tells a hidden event (%q) from none (%q)", tool.name, hidden, none)
		}
	}
	for _, in := range []EventWriteIn{{Cancel: true}, {ID: id, Cancel: true, Answer: "yes"}, {Answer: "yes"}} {
		if msg := call(t, a, "event_write", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%+v = %q", in, msg)
		}
	}
	read := e.session(t, e.scopedKey(t, "a@example.com", apikey.ScopeRead))
	mustCall(t, read, "events", list, &teamevents.Listing{})
	if msg := call(t, read, "event_write", EventWriteIn{ID: id, Answer: "yes"}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key writes: %q", msg)
	}
	out = teamevents.Listing{}
	mustCall(t, a, "event_write", EventWriteIn{ID: id, Day: date, Scope: "following", Cancel: true}, &out)
	if len(out.Items) != 0 {
		t.Errorf("after cancelling = %+v", out)
	}
	items, _, err := e.notes.Feed(context.Background(), e.pages, e.store, bob.ID, 0, 10)
	if err != nil || len(items) != 1 || items[0].Kind != notify.KindEvent {
		t.Fatalf("notes = %+v %v", items, err)
	}
	var notes struct{ Items []struct{ Kind, Ref string } }
	mustCall(t, b, "notifications", struct{}{}, &notes)
	if len(notes.Items) != 1 || strings.Contains(notes.Items[0].Ref, "{") || !strings.Contains(notes.Items[0].Ref, "Họp") {
		t.Errorf("notifications = %+v", notes)
	}
}
