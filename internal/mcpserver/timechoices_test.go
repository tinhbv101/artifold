package mcpserver

import (
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/timechoice"
)

func TestMCP_TimeChoices(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	_, keyC := e.user(t, "c@example.com")
	a, b, c := e.session(t, keyA), e.session(t, keyB), e.session(t, keyC)
	date := time.Now().UTC().AddDate(0, 0, 7).Format(time.DateOnly)
	var out timechoice.Listing
	mustCall(t, a, "time_choice_write", TimeChoiceWriteIn{Body: timechoice.Body{Title: "Họp", Timezone: "Asia/Ho_Chi_Minh", Minutes: 30, Starts: []string{date + "T09:00", date + "T10:00"}, People: []string{"b@example.com"}}}, &out)
	if len(out.Items) != 1 || out.Items[0].State != timechoice.Open || len(out.Items[0].People) != 1 {
		t.Fatalf("asked = %+v", out)
	}
	id := out.Items[0].ID
	title, start, end, zone, private := "Khám bệnh", date+"T09:00", date+"T09:30", "Asia/Ho_Chi_Minh", true
	in := EventWriteIn{}
	in.Title, in.Start, in.End, in.Timezone, in.Private = &title, &start, &end, &zone, &private
	mustCall(t, b, "event_write", in, nil)
	mustCall(t, b, "time_choices", TimeChoicesIn{ID: id}, &out)
	if out.Items[0].Slots[0].Taken != timechoice.Busy {
		t.Errorf("own marks = %+v", out.Items[0].Slots)
	}
	out = timechoice.Listing{}
	mustCall(t, a, "time_choices", TimeChoicesIn{ID: id}, &out)
	if s := out.Items[0]; s.Slots[0].Taken != "" || s.People[0].Away != nil {
		t.Errorf("the author learns of an event: %+v", s)
	}
	yes := []timechoice.Answer{{Slot: 1, Answer: "yes"}, {Slot: 2, Answer: "no"}}
	for _, tool := range []struct {
		name     string
		in, none any
	}{
		{"time_choices", TimeChoicesIn{ID: id}, TimeChoicesIn{ID: "NOPE"}}, {"time_choice_write", TimeChoiceWriteIn{ID: id, Answers: yes}, TimeChoiceWriteIn{ID: "NOPE", Answers: yes}},
		{"time_choice_write", TimeChoiceWriteIn{ID: id, Decide: 1}, TimeChoiceWriteIn{ID: "NOPE", Decide: 1}}, {"time_choice_write", TimeChoiceWriteIn{ID: id, Close: true}, TimeChoiceWriteIn{ID: "NOPE", Close: true}},
	} {
		if hidden, none := call(t, c, tool.name, tool.in, nil), call(t, c, tool.name, tool.none, nil); hidden == "" || hidden != none {
			t.Errorf("%s tells a hidden question (%q) from none (%q)", tool.name, hidden, none)
		}
	}
	for _, in := range []TimeChoiceWriteIn{{Close: true}, {Decide: 1}, {Answers: yes}, {ID: id}, {ID: id, Close: true, Decide: 1}, {ID: id, Decide: 1, Answers: yes}, {ID: id, Decide: 1, Body: timechoice.Body{Title: "x"}}} {
		if msg := call(t, a, "time_choice_write", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%+v = %q", in, msg)
		}
	}
	mustCall(t, b, "time_choice_write", TimeChoiceWriteIn{ID: id, Answers: yes}, &out)
	if out.Items[0].Slots[1].Answer != "no" || out.Items[0].Answered != 1 {
		t.Errorf("answered = %+v", out)
	}
	if msg := call(t, b, "time_choice_write", TimeChoiceWriteIn{ID: id, Decide: 1}, nil); !strings.Contains(msg, "author") {
		t.Errorf("an asked person decides: %q", msg)
	}
	read := e.session(t, e.scopedKey(t, "a@example.com", apikey.ScopeRead))
	mustCall(t, read, "time_choices", TimeChoicesIn{}, &out)
	if msg := call(t, read, "time_choice_write", TimeChoiceWriteIn{ID: id, Decide: 1}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key decides: %q", msg)
	}
	mustCall(t, a, "time_choice_write", TimeChoiceWriteIn{ID: id, Decide: 1}, &out)
	if out.Items[0].Chosen != 1 || out.Items[0].EventID == "" {
		t.Errorf("decided = %+v", out)
	}
}
