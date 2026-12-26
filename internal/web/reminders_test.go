package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func (e testEnv) fire(t *testing.T) []notify.Note {
	t.Helper()
	notes, err := notify.NewStore(e.db, func() time.Time { return time.Now().Add(48 * time.Hour) }).FireReminders(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return notes
}

func TestRemindersOnThePageAndInTheActivityList(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, viewer := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com")
	p := owner.create("Kế hoạch")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	viewer.form("/a/"+p.ID+"/comments", url.Values{"body": {"xem lại"}})
	cs, err := e.ps.ListComments(ctx, owner.user, p.ID)
	if err != nil || len(cs) != 1 {
		t.Fatalf("comments = %+v %v", cs, err)
	}
	ref := "c" + strconv.FormatInt(cs[0].ID, 10)
	path := "/a/" + p.ID + "/reminders"
	body := viewer.get("/a/" + p.ID).Body.String()
	for _, want := range []string{`data-remind="` + path + `">`, `data-remind="` + path + `" data-ref="` + ref + `"`, `id="remind"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	at := time.Now().Add(24 * time.Hour).UTC().Truncate(time.Second)
	form := func(at, note string) url.Values { return url.Values{"at": {at}, "note": {note}, "ref": {ref}} }
	for _, bad := range []string{"", "2027-01-04T09:00", "2001-01-01T00:00:00Z"} {
		if w := viewer.form(path, form(bad, "")); w.Code != http.StatusBadRequest {
			t.Errorf("at %q = %d", bad, w.Code)
		}
	}
	if w := viewer.form(path, form(at.Format(time.RFC3339), "<b>gọi An</b>")); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/my-work?kind=reminder" {
		t.Fatalf("add = %d %q", w.Code, w.Header().Get("Location"))
	}
	list, err := e.notes.Reminders(ctx, e.ps, viewer.user.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v %v", list, err)
	}
	one := "/reminders/" + strconv.FormatInt(list[0].ID, 10)
	body = viewer.get("/my-work").Body.String()
	for _, want := range []string{`href="/a/` + p.ID + `#comments"`, "&lt;b&gt;gọi An&lt;/b&gt;", `data-remind="` + one + `"`, `data-at="` + at.Format(time.RFC3339) + `"`, `action="` + one + `/delete"`, `id="remind"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the list lacks %s", want)
		}
	}
	if body := viewer.get("/activity").Body.String(); strings.Contains(body, "gọi An") || !strings.Contains(body, `href="/my-work?kind=reminder"`) {
		t.Error("the activity list still holds open reminders, or does not say where they are")
	}
	for _, where := range []string{"/activity", "/my-work", "/calendar", "/a/" + p.ID} {
		if strings.Contains(owner.get(where).Body.String(), "gọi An") {
			t.Errorf("the owner reads the note on %s", where)
		}
	}
	for _, act := range []string{one, one + "/delete"} {
		if w := owner.form(act, form(at.Format(time.RFC3339), "x")); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "đã được gửi hoặc đã xoá") {
			t.Errorf("another person at %s = %d", act, w.Code)
		}
	}
	if w := viewer.form(one, form(at.Add(time.Hour).Format(time.RFC3339), "gọi Bình")); w.Code != http.StatusSeeOther {
		t.Fatalf("change = %d", w.Code)
	}
	if err := e.ps.RemoveShare(ctx, owner.user, p.ID, viewer.user.Email); err != nil {
		t.Fatal(err)
	}
	for _, step := range [][2]string{{"open", "/my-work"}, {"sent", "/activity"}} {
		when, where := step[0], step[1]
		if when == "sent" {
			e.fire(t)
		}
		body = viewer.get(where).Body.String()
		if !strings.Contains(body, "gọi Bình") || strings.Contains(body, "Kế hoạch") || strings.Contains(body, p.ID) || strings.Contains(body, "owner@example.com") {
			t.Errorf("%s reminder of a lost page: %s", when, body)
		}
	}
	if !strings.Contains(body, "Lời nhắc về một trang không còn mở được") {
		t.Error("the notification does not say that the page is lost")
	}
	if w := viewer.form(one+"/delete", url.Values{}); w.Code != http.StatusBadRequest {
		t.Errorf("deleting a sent reminder = %d", w.Code)
	}
}

func TestAFiredReminderInTheActivityList(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	p := owner.create("Kế hoạch")
	owner.form("/a/"+p.ID+"/reminders", url.Values{"at": {time.Now().Add(time.Hour).Format(time.RFC3339)}, "note": {"gọi An"}})
	if n := len(e.fire(t)); n != 1 {
		t.Fatalf("fired %d", n)
	}
	body := owner.get("/activity").Body.String()
	if !strings.Contains(body, "Lời nhắc của bạn:") || !strings.Contains(body, "gọi An") || !strings.Contains(body, `href="/a/`+p.ID+`"`) || strings.Contains(owner.get("/my-work").Body.String(), "gọi An") {
		t.Errorf("activity = %s", body)
	}
	if err := e.ps.Delete(context.Background(), owner.user, p.ID); err != nil {
		t.Fatal(err)
	}
	if body := owner.get("/a/" + p.ID).Body.String(); strings.Contains(body, "data-remind=") {
		t.Error("a page in the trash offers a reminder")
	}
}

func TestAGuestRemindsThemselves(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@example.com")
	p, other := owner.create("Kế hoạch"), owner.create("Khác")
	if err := e.ps.InviteGuest(ctx, owner.user, p.ID, "guest@out.example", "view", time.Now().AddDate(0, 0, 30)); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "guest@out.example")
	if !strings.Contains(guest.get("/a/"+p.ID).Body.String(), `data-remind="/a/`+p.ID+`/reminders"`) {
		t.Error("the guest is not offered a reminder")
	}
	v := url.Values{"at": {time.Now().Add(time.Hour).Format(time.RFC3339)}}
	if w := guest.form("/a/"+p.ID+"/reminders", v); w.Code != http.StatusSeeOther {
		t.Errorf("guest adds = %d", w.Code)
	}
	if w := guest.form("/a/"+other.ID+"/reminders", v); w.Code != http.StatusNotFound {
		t.Errorf("guest adds elsewhere = %d", w.Code)
	}
	if !strings.Contains(guest.get("/my-work").Body.String(), `data-remind="/reminders/`) {
		t.Error("the guest has no list")
	}
}

func TestReminderLeavesNoTrace(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.com")
	p := owner.create("Kế hoạch")
	tables := func() string {
		out := ""
		for _, q := range []string{"SELECT COUNT(*) FROM audit_log", "SELECT COUNT(*) FROM page_views_user", "SELECT COUNT(*) FROM page_visits"} {
			var n int
			if err := e.db.QueryRow(q).Scan(&n); err != nil {
				t.Fatal(err)
			}
			out += strconv.Itoa(n) + " "
		}
		return out
	}
	before := tables()
	owner.form("/a/"+p.ID+"/reminders", url.Values{"at": {time.Now().Add(time.Hour).Format(time.RFC3339)}, "note": {"gọi An"}})
	e.fire(t)
	if after := tables(); after != before {
		t.Errorf("audit and views went from %s to %s", before, after)
	}
}

func TestASnoozedReminderKeepsItsNote(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, viewer := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com")
	p := owner.create("Kế hoạch")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	viewer.form("/a/"+p.ID+"/reminders", url.Values{"at": {time.Now().Add(time.Hour).Format(time.RFC3339)}, "note": {"gọi An"}})
	notes := e.fire(t)
	if len(notes) != 1 {
		t.Fatalf("fired = %+v", notes)
	}
	viewer.form("/activity/"+strconv.FormatInt(notes[0].ID, 10)+"/snooze", url.Values{"preset": {"1h"}})
	for _, lost := range []bool{false, true} {
		if lost {
			if err := e.ps.RemoveShare(ctx, owner.user, p.ID, viewer.user.Email); err != nil {
				t.Fatal(err)
			}
		}
		_, body, ok := strings.Cut(viewer.get("/activity").Body.String(), `id="snoozed-title"`)
		if !ok || !strings.Contains(body, "gọi An") || strings.Contains(body, "&#34;note&#34;") {
			t.Errorf("lost %v: the snoozed part = %s", lost, body)
		}
		if strings.Contains(body, "Kế hoạch") == lost || strings.Contains(body, p.ID) == lost {
			t.Errorf("lost %v: title or page id: %s", lost, body)
		}
	}
}
