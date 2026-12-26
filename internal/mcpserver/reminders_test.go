package mcpserver

import (
	"strings"
	"testing"
	"time"
)

func TestMCP_Reminders(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	var p PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Kế hoạch", Files: site("x")}, &p)
	at := time.Now().Add(time.Hour).Format(time.RFC3339)
	note := "gọi An"
	for name, in := range map[string]RemindIn{
		"nothing":      {},
		"both":         {PageID: p.ID, ID: 1, At: at},
		"no time":      {PageID: p.ID},
		"a past time":  {PageID: p.ID, At: "2001-01-01T00:00:00Z"},
		"no offset":    {PageID: p.ID, At: "2027-01-01T00:00:00"},
		"delete what":  {PageID: p.ID, At: at, Delete: true},
		"unknown page": {PageID: "nope", At: at},
	} {
		if msg := call(t, a, "remind", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%s: %q", name, msg)
		}
	}
	if msg := call(t, b, "remind", RemindIn{PageID: p.ID, At: at}, nil); msg != "not found" {
		t.Errorf("a page out of reach: %q", msg)
	}
	var out RemindersOut
	mustCall(t, a, "remind", RemindIn{PageID: p.ID, At: at, Note: &note}, &out)
	if len(out.Reminders) != 1 || out.Reminders[0].PageTitle != "Kế hoạch" || out.Reminders[0].Note != note {
		t.Fatalf("added = %+v", out)
	}
	id := out.Reminders[0].ID
	if msg := call(t, b, "remind", RemindIn{ID: id, Delete: true}, nil); !strings.Contains(msg, "no open reminder") {
		t.Errorf("another person deletes it: %q", msg)
	}
	mustCall(t, b, "reminders", RemindersIn{}, &out)
	if len(out.Reminders) != 0 {
		t.Errorf("another person sees %+v", out)
	}
	later := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339)
	mustCall(t, a, "remind", RemindIn{ID: id, At: later}, &out)
	if len(out.Reminders) != 1 || out.Reminders[0].At != later || out.Reminders[0].Note != note {
		t.Errorf("changed = %+v", out)
	}
	mustCall(t, a, "remind", RemindIn{ID: id, Delete: true}, &out)
	if len(out.Reminders) != 0 {
		t.Errorf("deleted = %+v", out)
	}
}
