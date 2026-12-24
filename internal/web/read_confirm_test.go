package web

import (
	"context"
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func askReads(t *testing.T, c client, id string, v url.Values) {
	t.Helper()
	if w := c.form("/a/"+id+"/reads", v); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/a/"+id+"#reads-panel" {
		t.Fatalf("ask = %d %s %s", w.Code, w.Header().Get("Location"), w.Body)
	}
}

func TestReadersConfirmFromTheBar(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner, an, binh := e.login(t, "owner@x.com"), e.login(t, "an@x.com"), e.login(t, "binh@x.com")
	p := owner.create("Nội quy")
	for _, who := range []string{"an@x.com", "binh@x.com"} {
		if err := e.ps.SetShare(ctx, owner.user, p.ID, who, pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	path := "/a/" + p.ID
	const button = "Tôi đã đọc"
	if body := an.get(path).Body.String(); strings.Contains(body, button) || strings.Contains(body, "reads-panel") {
		t.Error("a bar or a panel without a request")
	}
	if body := owner.get(path + "/reads/new").Body.String(); !strings.Contains(body, "an@x.com") || !strings.Contains(body, "binh@x.com") || strings.Contains(body, "owner@x.com") {
		t.Errorf("dialog = %s", body)
	}
	day := time.Now().Format(time.DateOnly)
	askReads(t, owner, p.ID, url.Values{"who": {"some"}, "people": {"an@x.com"}, "due": {day}})
	body := an.get(path).Body.String()
	if !strings.Contains(body, button) || !strings.Contains(body, `action="`+path+`/reads/1/confirm"`) || strings.Contains(body, `id="reads-panel"`) {
		t.Errorf("the reader's page = %s", body)
	}
	if strings.Contains(binh.get(path).Body.String(), button) {
		t.Error("someone who was not asked sees the bar")
	}
	if inbox := an.get("/activity").Body.String(); !strings.Contains(inbox, "Cần đọc") || !strings.Contains(inbox, "Nội quy") {
		t.Error("the inbox does not list the page to read")
	}
	if w := owner.get(path + "/reads"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "an@x.com") {
		t.Errorf("the owner's panel = %d", w.Code)
	}
	if w := an.get(path + "/reads"); w.Code != http.StatusForbidden {
		t.Errorf("a reader opens the names = %d", w.Code)
	}
	if w := an.get(path + "/reads/1/export.csv"); w.Code != http.StatusForbidden {
		t.Errorf("a reader exports the names = %d", w.Code)
	}

	if w := owner.form(path+"/reads", url.Values{"who": {"all"}}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "trang chưa thay đổi") {
		t.Errorf("a second request for the same content = %d", w.Code)
	}
	if _, err := e.ps.NewVersion(ctx, owner.user, p.ID, 1, []pages.File{{Path: "index.html", Data: []byte("mới")}}, nil); err != nil {
		t.Fatal(err)
	}
	askReads(t, owner, p.ID, url.Values{"who": {"all"}})
	if w := an.form(path+"/reads/1/confirm", url.Values{}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "yêu cầu mới") {
		t.Errorf("confirming a replaced round = %d", w.Code)
	}
	if !strings.Contains(an.get(path).Body.String(), button) {
		t.Error("the replaced round was confirmed silently")
	}
	for range 2 {
		if w := an.form(path+"/reads/2/confirm", url.Values{}); w.Code != http.StatusSeeOther {
			t.Fatalf("confirm = %d", w.Code)
		}
	}
	if body := an.get(path).Body.String(); strings.Contains(body, button) || !strings.Contains(body, "Bạn đã xác nhận") {
		t.Error("the page does not say that the reader confirmed")
	}
	if strings.Contains(an.get("/activity").Body.String(), "Cần đọc") {
		t.Error("a confirmed page is still to read")
	}
	if first := owner.get(path + "/reads?round=1").Body.String(); !strings.Contains(first, "an@x.com") || strings.Contains(first, "binh@x.com") {
		t.Error("the first round is not readable")
	}
	if w := owner.form(path+"/reads/2/remind", url.Values{}); w.Code != http.StatusBadRequest {
		t.Errorf("a reminder on the day of the request = %d", w.Code)
	}
	if w := an.form(path+"/reads/x/confirm", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("no round = %d", w.Code)
	}
}

func TestReadBarLeavesFullScreenOnPhonesUntilConfirmed(t *testing.T) {
	e := newTestEnv(t)
	owner, an := e.login(t, "owner@x.com"), e.login(t, "an@x.com")
	p := owner.create("Bảng")
	if _, err := e.db.Exec(`UPDATE pages SET live_kind = 'board' WHERE id = ?`, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "an@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	full := func() bool { return strings.Contains(an.get("/a/"+p.ID).Body.String(), "space-y-5 board-full") }
	if !full() {
		t.Fatal("a live page is not full screen on phones")
	}
	askReads(t, owner, p.ID, url.Values{"who": {"all"}})
	if full() {
		t.Error("the frame covers the bar")
	}
	an.form("/a/"+p.ID+"/reads/1/confirm", url.Values{})
	if !full() {
		t.Error("full screen does not come back")
	}
}

func TestReadExportEscapesFormulas(t *testing.T) {
	e := newTestEnv(t)
	owner, an := e.login(t, "owner@x.com"), e.login(t, "an@x.com")
	p := owner.create("Nội quy")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "an@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE users SET name = '=HYPERLINK("x")' WHERE id = ?`, an.user.ID); err != nil {
		t.Fatal(err)
	}
	askReads(t, owner, p.ID, url.Values{"who": {"all"}})
	w := owner.get("/a/" + p.ID + "/reads/1/export.csv")
	rows, err := csv.NewReader(strings.NewReader(strings.TrimPrefix(w.Body.String(), "\ufeff"))).ReadAll()
	if err != nil || len(rows) != 2 {
		t.Fatalf("csv = %q %v", w.Body, err)
	}
	if got := fmt.Sprint(rows[1]); got != `['=HYPERLINK("x") an@x.com Chưa xác nhận ]` {
		t.Errorf("row = %s", got)
	}
	if ct := w.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") || !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("headers = %v", w.Header())
	}
}

func TestReadRequestsStayInsideTheTeam(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	e.login(t, "an@x.com")
	p := owner.create("Nội quy")
	if err := e.ps.SetShare(ctx, owner.user, p.ID, "an@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.InviteGuest(ctx, owner.user, p.ID, "guest@out.test", "edit", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	tok, err := e.ps.EnablePublicLink(ctx, owner.user, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	askReads(t, owner, p.ID, url.Values{"who": {"all"}})
	guest := e.loginGuest(t, "guest@out.test")
	for name, body := range map[string]string{"guest": guest.get("/a/" + p.ID).Body.String(), "public link": anonGet(e.srv, "/p/"+tok).Body.String()} {
		if !strings.Contains(body, "Nội quy") {
			t.Errorf("%s: the page does not open", name)
		}
		for _, s := range []string{"đã đọc", "reads", "an@x.com"} {
			if strings.Contains(body, s) {
				t.Errorf("%s sees %q", name, s)
			}
		}
	}
	for _, path := range []string{"/reads", "/reads/new", "/reads/1/export.csv"} {
		if w := guest.get("/a/" + p.ID + path); w.Code != http.StatusNotFound {
			t.Errorf("guest %s = %d", path, w.Code)
		}
	}
	if w := guest.form("/a/"+p.ID+"/reads", url.Values{"who": {"all"}}); w.Code != http.StatusNotFound {
		t.Errorf("guest asks = %d", w.Code)
	}
}
