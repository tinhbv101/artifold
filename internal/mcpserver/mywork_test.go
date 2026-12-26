package mcpserver

import (
	"strings"
	"testing"
	"time"

	"teampages/internal/agenda"
)

func TestMCP_MyWorkIsTheUsersOwn(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	var p PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Kế hoạch", Files: site("x")}, &p)
	at, note := time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "gọi Bình"
	mustCall(t, a, "remind", RemindIn{PageID: p.ID, At: at, Note: &note}, &RemindersOut{})
	var out agenda.Work
	mustCall(t, a, "my_work", MyWorkIn{Timezone: "Asia/Ho_Chi_Minh"}, &out)
	if len(out.Items) != 1 || out.Items[0].Title != note || out.Items[0].At != at || out.Items[0].PageID != p.ID || out.Timezone != "Asia/Ho_Chi_Minh" {
		t.Errorf("own = %+v", out)
	}
	out = agenda.Work{}
	mustCall(t, b, "my_work", MyWorkIn{}, &out)
	if len(out.Items) != 0 {
		t.Errorf("another user = %+v", out)
	}
	if msg := call(t, a, "my_work", MyWorkIn{Timezone: "Nowhere/Land"}, nil); msg == "" || strings.Contains(msg, "internal error") {
		t.Errorf("a made-up zone = %q", msg)
	}
	if !readTools["my_work"] {
		t.Error("a read-only key cannot list the work")
	}
}

func TestMCP_MyWorkLeavesPagesToConfirmOut(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	a := e.session(t, key)
	if msg := call(t, a, "my_work", MyWorkIn{Kind: agenda.KindRead}, nil); msg == "" || strings.Contains(msg, "internal error") {
		t.Errorf("kind read = %q", msg)
	}
	if !strings.Contains(myWorkDesc, "confirm reading are not listed") {
		t.Error("the description does not say so")
	}
}
