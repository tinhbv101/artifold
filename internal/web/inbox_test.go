package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestActivitySnooze(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com")
	p := owner.create("Kế hoạch")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.note(t, viewer.user.ID, owner.user.ID, "comment", p.ID, "c1")
	list, err := e.notes.List(context.Background(), viewer.user.ID, 0, 10)
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %+v, %v", list, err)
	}
	path := "/activity/" + strconv.FormatInt(list[0].ID, 10) + "/snooze"
	if body := viewer.get("/activity").Body.String(); !strings.Contains(body, `action="`+path+`"`) || !strings.Contains(body, "Ngày mai 08:00") {
		t.Fatalf("activity lacks the snooze form: %s", body)
	}
	if w := owner.form(path, url.Values{"preset": {"1h"}}); w.Code != http.StatusNotFound {
		t.Fatalf("snoozing another user's note = %d", w.Code)
	}
	if w := viewer.form(path, url.Values{"preset": {"soon"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad preset = %d", w.Code)
	}
	if w := viewer.form(path, url.Values{"preset": {"1h"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/activity" {
		t.Fatalf("snooze = %d %q", w.Code, w.Header().Get("Location"))
	}
	if n, _ := e.notes.Unread(context.Background(), viewer.user.ID); n != 0 {
		t.Fatalf("unread after snooze = %d", n)
	}
	body := viewer.get("/activity").Body.String()
	if !strings.Contains(body, "Đã hoãn") || !strings.Contains(body, "Kế hoạch") || !strings.Contains(body, `name="preset" value="off"`) {
		t.Fatalf("activity lacks the snoozed section: %s", body)
	}
}

func TestPageWatchSetting(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer, other := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com"), e.login(t, "other@example.com")
	p := owner.create("Kế hoạch")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	path := "/a/" + p.ID + "/watch"
	if body := viewer.get("/a/" + p.ID).Body.String(); !strings.Contains(body, `action="`+path+`"`) || !strings.Contains(body, "Tắt thông báo") {
		t.Fatalf("page lacks the watch menu: %s", body)
	}
	if w := other.form(path, url.Values{"mode": {"watch"}}); w.Code != http.StatusNotFound {
		t.Fatalf("watch by a non-viewer = %d", w.Code)
	}
	if w := viewer.form(path, url.Values{"mode": {"loud"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad mode = %d", w.Code)
	}
	if w := viewer.form(path, url.Values{"mode": {"mute"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/a/"+p.ID {
		t.Fatalf("mute = %d %q", w.Code, w.Header().Get("Location"))
	}
	if m, _ := e.notes.Watch(context.Background(), viewer.user.ID, p.ID); m != notify.WatchMute {
		t.Fatalf("mode = %q", m)
	}
	if w := viewer.form(path, url.Values{"mode": {"watch"}, "back": {"activity"}}); w.Header().Get("Location") != "/activity" {
		t.Fatalf("back to activity = %q", w.Header().Get("Location"))
	}
	if w := viewer.form(path, url.Values{"mode": {"default"}, "back": {"//evil.example"}}); w.Header().Get("Location") != "/a/"+p.ID {
		t.Fatalf("back is not limited: %q", w.Header().Get("Location"))
	}
	e.note(t, viewer.user.ID, owner.user.ID, "comment", p.ID, "c1")
	if body := viewer.get("/activity").Body.String(); !strings.Contains(body, `action="`+path+`"`) {
		t.Fatalf("activity row lacks the mute form: %s", body)
	}
}

func TestMyThreadsPage(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com")
	p, hidden := owner.create("Kế hoạch"), owner.create("Bí mật")
	for _, id := range []string{p.ID, hidden.ID} {
		if err := e.ps.SetShare(context.Background(), owner.user, id, viewer.user.Email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
		if _, err := e.ps.AddComment(context.Background(), viewer.user, id, "góp ý "+id); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.ps.RemoveShare(context.Background(), owner.user, hidden.ID, viewer.user.Email); err != nil {
		t.Fatal(err)
	}
	if body := viewer.get("/activity").Body.String(); !strings.Contains(body, `href="/activity/threads"`) {
		t.Fatal("activity lacks the link to my threads")
	}
	w := viewer.get("/activity/threads")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "Góp ý của tôi") || !strings.Contains(body, "góp ý "+p.ID) ||
		!strings.Contains(body, `href="/a/`+p.ID+`#comments"`) {
		t.Fatalf("threads = %d %s", w.Code, body)
	}
	if strings.Contains(body, "Bí mật") || strings.Contains(body, hidden.ID) {
		t.Fatal("threads list a page the user can no longer view")
	}
}
