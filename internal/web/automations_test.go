package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/templates"
)

func newAutomationsEnv(t *testing.T) (testEnv, *automations.Service) {
	t.Helper()
	e := newTestEnv(t)
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	ls := live.NewStore(e.db, time.Now)
	liveSrv := live.NewServer(ls, e.hub, liveAccess{e.ps, e.store}, testCfg.SigningKey, testKinds, time.Now)
	autos := automations.New(automations.Deps{DB: e.db, Pages: e.ps, Live: liveSrv, Users: e.store, AppOrigin: testCfg.AppOrigin, Now: time.Now})
	e.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Pages: e.ps, Notify: e.notes, Monitor: e.mon, Live: liveSrv, Automations: autos})
	return e, autos
}

func TestAutomationEditorFlow(t *testing.T) {
	e, autos := newAutomationsEnv(t)
	c := e.login(t, "owner@example.com")
	p, err := e.ps.Create(context.Background(), c.user, "Bảng việc", templates.Shell(tasks.Kind.Name, "Bảng việc", nil))
	if err != nil {
		t.Fatal(err)
	}
	w := c.get("/automations")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Tự động hoá") || !strings.Contains(w.Body.String(), "Bảng việc") {
		t.Fatalf("list: %d", w.Code)
	}
	form := url.Values{"name": {"Xong thì báo"}, "scope": {"page:" + p.ID}, "trigger": {"task.moved"},
		"c0_field": {"to_column_title"}, "c0_op": {"equals"}, "c0_value": {"Xong"},
		"a0_type": {"notify"}, "a0_users": {"owner@example.com"}, "a0_text": {"{{card_title}} xong"},
		"a1_type": {"append_row"}, "a1_page": {p.ID}, "a1_cells": {"A = {{card_title}}\nB = {{date}}"}}
	if w := c.form("/automations", form); w.Code != http.StatusSeeOther {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	list, err := autos.List(context.Background(), c.user.ID)
	if err != nil || len(list) != 1 {
		t.Fatalf("rules = %+v %v", list, err)
	}
	r := list[0]
	if r.PageID != p.ID || len(r.Conditions) != 1 || len(r.Actions) != 2 || r.Actions[0].Users[0] != c.user.ID ||
		len(r.Actions[1].Cells) != 2 || r.Actions[1].Cells[1].Value != "{{date}}" {
		t.Fatalf("rule = %+v", r)
	}
	path := "/automations/" + strconv.FormatInt(r.ID, 10)
	if w := c.get(path); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Nhật ký chạy") || !strings.Contains(w.Body.String(), "{{card_title}} xong") {
		t.Fatalf("edit page: %d", w.Code)
	}
	if w := c.form(path+"/toggle", url.Values{"on": {"0"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("toggle: %d", w.Code)
	}
	if got, _ := autos.Get(context.Background(), c.user.ID, r.ID); got.Enabled {
		t.Fatal("still enabled")
	}
	bad := url.Values{"name": {"x"}, "scope": {"page:" + p.ID}, "trigger": {"comment"}, "a0_type": {"move_card"}, "a0_column": {"Xong"}}
	if w := c.form("/automations", bad); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "từ khoá") {
		t.Fatalf("invalid: %d", w.Code)
	}
	other := e.login(t, "other@example.com")
	if w := other.get(path); w.Code != http.StatusNotFound {
		t.Fatalf("other user: %d", w.Code)
	}
	if w := c.form(path+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", w.Code)
	}
}
