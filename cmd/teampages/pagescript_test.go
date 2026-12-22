package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/templates"
	"teampages/internal/thumbs"
)

func (e claimEnv) edit(t *testing.T, u auth.User, page, kind string, ops ...live.Op) {
	t.Helper()
	if _, err := e.a.liveSrv.Update(context.Background(), u.ID, page, kind, len(ops), func(int64, []live.Record) ([]live.Op, error) { return ops, nil }); err != nil {
		t.Fatal(err)
	}
}

func (e claimEnv) sheet(t *testing.T, u auth.User, a1Ops ...sheet.A1Op) pages.Page {
	t.Helper()
	p := e.page(t, u, "Lương", templates.Shell(sheet.Kind.Name, "Lương", nil)...)
	if _, err := e.a.liveSrv.Update(context.Background(), u.ID, p.ID, sheet.Kind.Name, 10, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return sheet.Expand(sheet.Load(recs), a1Ops, func() string { return "x1" })
	}); err != nil {
		t.Fatal(err)
	}
	return p
}

func sumCard(t *testing.T, id, page string) live.Op {
	t.Helper()
	b, err := json.Marshal(dashboard.Card{Type: "kpi", W: 3, H: 2, Source: &dashboard.Source{Page: page, Kind: "sheet", Range: "A1:A3", Agg: "sum"}})
	if err != nil {
		t.Fatal(err)
	}
	return live.Op{Op: "set", Coll: "cards", ID: id, Data: b}
}

func (e claimEnv) share(t *testing.T, owner auth.User, page string, with auth.User, r pages.Role) {
	t.Helper()
	if err := e.a.pages.SetShare(context.Background(), owner, page, with.Email, r); err != nil {
		t.Fatal(err)
	}
}

func (e claimEnv) tokens(t *testing.T, sess, page string) map[string]string {
	t.Helper()
	frame := e.frameToken(t, sess, page)
	_, h := e.hello(t, frame, "stream")
	lt, _ := h["liveToken"].(string)
	if lt == "" {
		t.Fatal("no live token")
	}
	return map[string]string{"frame": frame, "live": lt}
}

func TestPageScriptCannotActAsItsViewer(t *testing.T) {
	e := newClaimEnv(t)
	mal, _ := e.user(t, "mal@example.com")
	vic, vicSess := e.user(t, "vic@example.com")
	type call struct{ method, route, body string }
	library := call{"GET", "library", ""}
	for _, tc := range []struct {
		kind  string
		calls []call
	}{
		{dashboard.Kind.Name, []call{{"GET", "computed", ""}, library}},
		{doc.Kind.Name, []call{{"GET", "draft/stream", ""}, {"POST", "draft/start", ""}, {"POST", "draft/ops", `{"ops":[]}`}, {"POST", "draft/publish", ""}, {"POST", "draft/discard", ""}}},
		{tasks.Kind.Name, []call{{"GET", "forge", ""}, {"POST", "forge", `{"card":"c1"}`}}},
		{live.Board.Name, []call{library, {"GET", "library/item?id=1", ""}, {"POST", "library", `{}`}, {"POST", "library/delete", `{"id":1}`}}},
	} {
		files := templates.Shell(tc.kind, "Trang", nil)
		for _, pure := range []bool{false, true} {
			fs := files
			if !pure {
				fs = scripted(files)
			}
			p := e.page(t, mal, "Trang", fs...)
			e.share(t, mal, p.ID, vic, pages.RoleEdit)
			if tc.kind == doc.Kind.Name {
				if _, err := e.a.liveSrv.DraftStart(context.Background(), vic.ID, p.ID); err != nil {
					t.Fatal(err)
				}
			}
			for name, tok := range e.tokens(t, vicSess, p.ID) {
				for _, c := range tc.calls {
					if name == "frame" && (c.method == "POST" && c.route != "forge" || strings.HasPrefix(c.route, "library")) {
						continue
					}
					var status int
					if c.route == "draft/stream" {
						status, _ = e.hello(t, tok, c.route)
					} else {
						status, _ = e.call(t, contentHost, c.method, "/t/"+tok+"/_live/"+c.route, "", c.body)
					}
					if (status == http.StatusForbidden) == pure {
						t.Errorf("%s page, pure=%v, %s token: %s %s = %d", tc.kind, pure, name, c.method, c.route, status)
					}
				}
			}
			if tc.kind == doc.Kind.Name {
				_, h := e.hello(t, e.frameToken(t, vicSess, p.ID), "stream")
				if can, _ := h["me"].(map[string]any)["canDraft"].(bool); can != pure {
					t.Errorf("pure=%v: canDraft %v", pure, can)
				}
				if has, _ := h["draft"].(bool); has && !pure {
					t.Error("a scripted page learns that the viewer keeps a draft")
				}
			}
		}
	}
}

func TestPublicAndRenderedDashboardsKeepTheirClaim(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	src := e.sheet(t, owner, sheet.A1Op{Set: "A1", Input: 777})
	for _, pure := range []bool{true, false} {
		files := templates.Shell(dashboard.Kind.Name, "Bảng", nil)
		if !pure {
			files = scripted(files)
		}
		d := e.page(t, owner, "Bảng", files...)
		e.edit(t, owner, d.ID, dashboard.Kind.Name, sumCard(t, "c1", src.ID), live.Op{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":1}`)})
		link, err := e.a.pages.EnablePublicLink(ctx, owner, d.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, body := e.call(t, appHost, "GET", "/p/"+link+"/frame-url?own=1", "", "")
		var out struct{ URL string }
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatalf("%v: %s", err, body)
		}
		_, render, err := signFrame(ctx, e.cfg, e.a.pages, d.ID, owner.ID)
		if err != nil {
			t.Fatal(err)
		}
		for name, u := range map[string]string{"public": out.URL, "render": render} {
			status, body := e.call(t, contentHost, "GET", "/t/"+tokenIn(t, u)+"/_live/computed", "", "")
			if ok := status == 200 && strings.Contains(body, "777"); ok != pure {
				t.Errorf("pure=%v %s: %d %s", pure, name, status, body)
			}
		}
	}
}

func TestOwnersFrameScriptCannotBindOrPublish(t *testing.T) {
	e := newClaimEnv(t)
	owner, ownerSess := e.user(t, "owner@example.com")
	src := e.sheet(t, owner, sheet.A1Op{Set: "A1", Input: 777})
	bind, _ := json.Marshal(map[string]any{"ops": []live.Op{sumCard(t, "c1", src.ID)}})
	public := `{"ops":[{"op":"set","coll":"settings","id":"main","data":{"public":1}}]}`
	text := `{"ops":[{"op":"set","coll":"cards","id":"t1","data":{"type":"text","x":0,"y":0,"w":2,"h":2,"title":"x"}}]}`
	for _, pure := range []bool{false, true} {
		files := templates.Shell(dashboard.Kind.Name, "Bảng", nil)
		if !pure {
			files = scripted(files)
		}
		d := e.page(t, owner, "Bảng", files...)
		lt := e.tokens(t, ownerSess, d.ID)["live"]
		for name, body := range map[string]string{"bind": string(bind), "public switch": public} {
			status, out := e.call(t, contentHost, "POST", "/t/"+lt+"/_live/ops", "", body)
			if (status == 200) != pure {
				t.Errorf("pure=%v %s = %d %s", pure, name, status, out)
			}
		}
		if status, out := e.call(t, contentHost, "POST", "/t/"+lt+"/_live/ops", "", text); status != 200 {
			t.Errorf("pure=%v ordinary write = %d %s", pure, status, out)
		}
	}
}

func TestKeyContentTokensAreViewOnly(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	u, sess := e.user(t, "owner@example.com")
	p := e.page(t, u, "Doc", templates.Shell(doc.Kind.Name, "Doc", nil)...)
	_, err := e.a.pages.AddAttachment(ctx, u, p.ID, "a.txt", strings.NewReader("xin chào"))
	if err != nil {
		t.Fatal(err)
	}
	thumb := thumbs.LivePath(e.cfg.DataDir, p.ID)
	if err := errors.Join(os.MkdirAll(filepath.Dir(thumb), 0o755), os.WriteFile(thumb, []byte("jpeg"), 0o600)); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"read", "full"} {
		_, body := e.call(t, appHost, "POST", "/api/v1/keys", sess, `{"name":"k","scope":"`+scope+`"}`)
		var kr struct {
			Key string
			ID  int64
		}
		if json.Unmarshal([]byte(body), &kr) != nil || kr.Key == "" {
			t.Fatal(body)
		}
		urls := map[string]bool{}
		for _, path := range []string{"/pages", "/pages/recent", "/pages/" + p.ID, "/pages/" + p.ID + "/frame-url", "/pages/" + p.ID + "/versions", "/pages/" + p.ID + "/attachments"} {
			status, body := e.call(t, appHost, "GET", "/api/v1"+path, kr.Key, "")
			if status != 200 {
				t.Fatalf("%s %s = %d", scope, path, status)
			}
			var v any
			if err := json.Unmarshal([]byte(body), &v); err != nil {
				t.Fatal(err)
			}
			contentURLs(v, urls)
		}
		if len(urls) < 3 {
			t.Fatalf("%s key: found only %d content URLs", scope, len(urls))
		}
		for raw := range urls {
			tok := tokenIn(t, raw)
			if status, h := e.hello(t, tok, "stream"); status == 200 && (h["liveToken"] != nil || h["me"].(map[string]any)["canEdit"] != false) {
				t.Errorf("%s key got a live token from %s", scope, raw)
			}
			for _, route := range []string{"_live/ops", "_live/presence", "_live/checkpoint", "_live/import", "_live/library", "_live/form-submit", "_live/forge",
				"_live/draft/start", "_live/draft/ops", "_live/draft/publish", "_live/draft/discard", "_att/1/comments", "_att/1/comments/1/delete"} {
				if status, body := e.call(t, contentHost, "POST", "/t/"+tok+"/"+route, "", `{"ops":[],"card":"c1","body":"x"}`); status != http.StatusForbidden {
					t.Errorf("%s key: POST %s = %d %s", scope, route, status, body)
				}
			}
			if status, _ := e.hello(t, tok, "draft/stream"); status != http.StatusForbidden {
				t.Errorf("%s key: draft stream = %d", scope, status)
			}
		}
	}
	if h := e.tokens(t, sess, p.ID); h["live"] == "" {
		t.Error("a session lost live editing")
	}
}

func contentURLs(v any, out map[string]bool) {
	switch x := v.(type) {
	case map[string]any:
		for _, c := range x {
			contentURLs(c, out)
		}
	case []any:
		for _, c := range x {
			contentURLs(c, out)
		}
	case string:
		if u, err := url.Parse(x); err == nil && strings.HasPrefix(u.Path, "/t/") {
			out[x] = true
		}
	}
}

func TestOwnerOfAnInheritingPageIsNotified(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	other, _ := e.user(t, "other@example.com")
	friend, _ := e.user(t, "friend@example.com")
	parent := e.page(t, owner, "Cha", pages.File{Path: "index.html", Data: []byte("x")})
	child := e.page(t, other, "Con", pages.File{Path: "index.html", Data: []byte("x")})
	e.share(t, owner, parent.ID, other, pages.RoleEdit)
	if err := e.a.pages.SetInherit(ctx, other, child.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	var asks *pages.AudienceError
	if err := e.a.pages.SetParent(ctx, other, child.ID, parent.ID, -1, ""); !errors.As(err, &asks) {
		t.Fatalf("nesting = %v", err)
	}
	if err := e.a.pages.SetParent(ctx, other, child.ID, parent.ID, -1, asks.Hash); err != nil {
		t.Fatal(err)
	}
	e.share(t, owner, parent.ID, friend, pages.RoleView)
	notes, err := e.a.notify.List(ctx, other.ID, 0, 10)
	if err != nil || !slices.ContainsFunc(notes, func(n notify.Note) bool {
		return n.Kind == notify.KindAudience && n.PageID == child.ID && n.ActorID == owner.ID
	}) {
		t.Fatalf("notes = %+v %v", notes, err)
	}
}

func TestRepeatedCardForgetsPeopleWhoLostTheBoard(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	gone, _ := e.user(t, "gone@example.com")
	p := e.page(t, owner, "Việc", templates.Shell(tasks.Kind.Name, "Việc", nil)...)
	e.share(t, owner, p.ID, gone, pages.RoleView)
	set := func(coll, id, data string) live.Op {
		return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	e.edit(t, owner, p.ID, tasks.Kind.Name, set("columns", "todo2", `{"at":"a0","title":"Làm"}`), set("columns", "done2", `{"at":"a9","title":"Xong","done":1}`),
		set("cards", "k1", fmt.Sprintf(`{"column":"todo2","at":"a0","title":"Họp","assignees":[%d,%d],"recur":{"every":"daily","interval":1}}`, owner.ID, gone.ID)))
	if err := e.a.pages.RemoveShare(ctx, owner, p.ID, gone.Email); err != nil {
		t.Fatal(err)
	}
	e.edit(t, owner, p.ID, tasks.Kind.Name, live.Op{Op: "patch", Coll: "cards", ID: "k1", Fields: map[string]json.RawMessage{"column": json.RawMessage(`"done2"`)}})
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		_, recs, err := e.a.live.Snapshot(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		b := tasks.Load(recs)
		for _, col := range b.Columns() {
			for _, c := range b.Cards(col.ID) {
				if c.From == "k1" {
					if !slices.Equal(c.Assignees, []int64{owner.ID}) {
						t.Fatalf("next assignees = %v", c.Assignees)
					}
					return
				}
			}
		}
	}
	t.Fatal("no next card")
}
