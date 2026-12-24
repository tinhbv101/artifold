package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func (e testEnv) note(t *testing.T, userID, actorID int64, kind, pageID, ref string) {
	t.Helper()
	if _, err := e.notes.Insert(context.Background(), []notify.Note{{UserID: userID, ActorID: actorID, Kind: kind, PageID: pageID, Ref: ref}}); err != nil {
		t.Fatal(err)
	}
}

const bellBadge = `data-unread-badge`

func TestActivityPageMarksRead(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com")
	p := owner.create("Kế hoạch")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.note(t, viewer.user.ID, owner.user.ID, "mention", p.ID, "tc1")
	e.note(t, viewer.user.ID, owner.user.ID, "reply", p.ID, "c7")
	e.note(t, viewer.user.ID, owner.user.ID, "comment", p.ID, "c8")
	e.note(t, viewer.user.ID, owner.user.ID, "share", p.ID, "")

	if home := viewer.get("/").Body.String(); !strings.Contains(home, bellBadge) || !strings.Contains(home, `href="/activity"`) {
		t.Fatalf("header lacks the bell badge: %s", home)
	}
	// A cross-site GET renders but marks nothing read.
	for _, site := range []string{"cross-site", "same-site"} {
		w := viewer.get("/activity", "Sec-Fetch-Site", site)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Kế hoạch") {
			t.Fatalf("%s activity = %d", site, w.Code)
		}
		if _, n, err := e.notes.Feed(context.Background(), e.ps, e.store, viewer.user.ID, 0, 0); err != nil || n != 4 {
			t.Fatalf("unread after %s /activity = %d, %v", site, n, err)
		}
	}
	w := viewer.get("/activity")
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("activity = %d", w.Code)
	}
	for _, want := range []string{
		"owner@example.com nhắc bạn trong", "trả lời bình luận trong", "owner@example.com bình luận trong", "chia sẻ", "với bạn", "Kế hoạch",
		`href="/a/` + p.ID + `#thread=c1"`, `href="/a/` + p.ID + `#comments"`, `href="/a/` + p.ID + `"`,
		`action="/activity/read"`, "Đánh dấu đã đọc tất cả",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("activity lacks %q", want)
		}
	}
	if strings.Contains(body, bellBadge) {
		t.Error("activity header still shows the badge after marking read")
	}
	if _, n, err := e.notes.Feed(context.Background(), e.ps, e.store, viewer.user.ID, 0, 0); err != nil || n != 0 {
		t.Fatalf("unread after /activity = %d, %v", n, err)
	}
	if strings.Contains(viewer.get("/").Body.String(), bellBadge) {
		t.Fatal("header shows the badge after reading")
	}

	e.note(t, viewer.user.ID, owner.user.ID, "comment", p.ID, "c9")
	if w := viewer.do(http.MethodPost, "/activity/read", nil, "", false); w.Code != http.StatusForbidden {
		t.Fatalf("read without csrf = %d", w.Code)
	}
	if w := viewer.form("/activity/read", url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/activity" {
		t.Fatalf("read all = %d %q", w.Code, w.Header().Get("Location"))
	}
	if n, _ := e.notes.Unread(context.Background(), viewer.user.ID); n != 0 {
		t.Fatalf("unread after read all = %d", n)
	}
	if empty := e.login(t, "new@example.com").get("/activity").Body.String(); !strings.Contains(empty, "Chưa có hoạt động nào") {
		t.Error("empty state missing")
	}
}

// The actor FK makes a missing actor unreachable through the store, so render the row directly.
func TestActivityUnknownActor(t *testing.T) {
	w := httptest.NewRecorder()
	item := notify.Item{Note: notify.Note{ID: 1, Kind: "mention", PageID: "p1"}, PageTitle: "Doc"}
	render(w, "activity", "layout", http.StatusOK, viewData{User: auth.User{ID: 1, Email: "an@example.com"}, Activity: []activityItem{itemOf(item, "vi")}})
	if body := w.Body.String(); !strings.Contains(body, "Ai đó nhắc bạn trong") {
		t.Fatalf("missing actor not shown as Ai đó: %s", body)
	}
}

func TestActivityHidesPagesNoLongerViewable(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com")
	p := owner.create("Secret plan")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.note(t, viewer.user.ID, owner.user.ID, "share", p.ID, "")
	if err := e.ps.RemoveShare(context.Background(), owner.user, p.ID, viewer.user.Email); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(viewer.get("/").Body.String(), bellBadge) {
		t.Error("badge counts a page the user can no longer view")
	}
	if body := viewer.get("/activity").Body.String(); strings.Contains(body, "Secret plan") {
		t.Error("activity lists a page the user can no longer view")
	}
}

func TestWebPeople(t *testing.T) {
	e := newTestEnv(t)
	an, bo, cy := e.login(t, "an@example.com"), e.login(t, "bo@example.com"), e.login(t, "cy@example.com")
	p := an.create("Doc")
	if err := e.ps.SetShare(context.Background(), an.user, p.ID, bo.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	w := bo.get("/a/" + p.ID + "/people")
	var got struct {
		People []struct{ Name, Email, Token string }
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got.People) != 2 || got.People[1].Token != "@bo" {
		t.Fatalf("people = %d %s", w.Code, w.Body)
	}
	if w := cy.get("/a/" + p.ID + "/people"); w.Code != http.StatusNotFound {
		t.Fatalf("stranger people = %d", w.Code)
	}
}

// The view page posts the people list into the frame only when that frame runs the current design runtime.
func TestViewPeopleOnlyForCurrentDesign(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@example.test")
	plain, d := owner.create("Báo cáo"), owner.createDesign("Mẫu")
	body, ct := multipartBody(t, map[string]string{"base_version": "1"}, map[string]string{"index.html": designShell})
	if w := owner.do(http.MethodPost, "/a/"+d.ID+"/versions", body, ct, true); w.Code != http.StatusSeeOther {
		t.Fatalf("design v2: %d %s", w.Code, w.Body)
	}
	for _, tc := range []struct {
		path string
		want bool
	}{{"/a/" + d.ID, true}, {"/a/" + d.ID + "?v=1", false}, {"/a/" + plain.ID, false}, {"/a/" + owner.createBoard("Bảng").ID, true}} {
		if got := strings.Contains(owner.get(tc.path).Body.String(), `data-people="/a/`); got != tc.want {
			t.Errorf("%s: data-people %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestViewMarksPageNotesRead(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@example.com"), e.login(t, "viewer@example.com")
	p, other := owner.create("Kế hoạch"), owner.create("Khác")
	for _, id := range []string{p.ID, other.ID} {
		if err := e.ps.SetShare(context.Background(), owner.user, id, viewer.user.Email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	e.note(t, viewer.user.ID, owner.user.ID, "mention", p.ID, "tc1")
	e.note(t, viewer.user.ID, owner.user.ID, "comment", p.ID, "c2")
	e.note(t, viewer.user.ID, owner.user.ID, "comment", other.ID, "c3")
	unread := func() int {
		t.Helper()
		n, err := e.notes.Unread(context.Background(), viewer.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if w := viewer.get("/a/"+p.ID, "Sec-Fetch-Site", "cross-site"); w.Code != http.StatusOK || unread() != 3 {
		t.Fatalf("cross-site view = %d, unread %d", w.Code, unread())
	}
	w := viewer.get("/a/" + p.ID)
	if w.Code != http.StatusOK || unread() != 1 {
		t.Fatalf("view = %d, unread %d; want 1", w.Code, unread())
	}
	if !strings.Contains(w.Body.String(), bellBadge) {
		t.Error("badge gone though another page still has an unread note")
	}
	if viewer.get("/a/" + other.ID); unread() != 0 {
		t.Fatalf("unread after opening the other page = %d", unread())
	}
}
