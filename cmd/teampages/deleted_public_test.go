package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/live"
	"teampages/internal/pages"
)

type visitorStream struct {
	t *testing.T
	r *bufio.Reader
}

func (v visitorStream) next(event string) string {
	v.t.Helper()
	for {
		line, err := v.r.ReadString('\n')
		if err != nil {
			v.t.Fatal(err)
		}
		if line != "event: "+event+"\n" {
			continue
		}
		data, err := v.r.ReadString('\n')
		if err != nil {
			v.t.Fatal(err)
		}
		return data
	}
}

func TestVisitorsNeverGetWhatWasDeleted(t *testing.T) {
	set := func(coll, id, data string) live.Op {
		return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	patch := func(coll, id, fields string) live.Op {
		var f map[string]json.RawMessage
		if err := json.Unmarshal([]byte(fields), &f); err != nil {
			t.Fatal(err)
		}
		return live.Op{Op: "patch", Coll: coll, ID: id, Fields: f}
	}
	del := func(coll, id string) live.Op { return live.Op{Op: "delete", Coll: coll, ID: id} }
	cases := []struct {
		name, kind          string
		start               []live.Op
		remove, touch, undo []live.Op
		purge               bool
	}{
		{"sheet tab", "sheet",
			[]live.Op{set("tabs", "t1", `{"name":"One"}`), set("tabs", "t2", `{"name":"SECRET tab"}`), set("cols", "c1", `{"tab":"t1","at":"a0"}`), set("cols", "c2", `{"tab":"t2","at":"a0"}`),
				set("rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":"KEEP"}}`), set("rows", "r2", `{"tab":"t2","at":"a0","c2":{"in":"SECRET cell"}}`)},
			[]live.Op{set("tabs", "t2", `{"name":"SECRET tab","gone":1}`)},
			[]live.Op{patch("rows", "r2", `{"c2":{"in":"SECRET again"}}`)},
			[]live.Op{set("tabs", "t2", `{"name":"SECRET tab"}`)}, false},
		{"sheet column", "sheet",
			[]live.Op{set("tabs", "t1", `{"name":"One"}`), set("cols", "c1", `{"tab":"t1","at":"a0"}`), set("cols", "c2", `{"tab":"t1","at":"a1"}`),
				set("rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":"KEEP"},"c2":{"in":"SECRET"}}`)},
			[]live.Op{set("cols", "c2", `{"tab":"t1","at":"a1","gone":1}`)},
			[]live.Op{patch("rows", "r1", `{"c1":{"in":"KEEP 2"}}`)},
			[]live.Op{set("cols", "c2", `{"tab":"t1","at":"a1"}`)}, false},
		{"design artboard", "design",
			[]live.Op{set("artboards", "a1", `{"name":"KEEP","kind":"web","x":0,"y":0,"w":300,"h":300}`), set("html", "a1", `{"html":"<p>KEEP</p>"}`),
				set("artboards", "a2", `{"name":"SECRET","kind":"web","x":400,"y":0,"w":300,"h":300}`), set("html", "a2", `{"html":"<p>SECRET</p>"}`), set("meta", "design", `{"v":1,"title":"D","order":["a1","a2"]}`)},
			[]live.Op{patch("artboards", "a2", `{"gone":1}`)},
			[]live.Op{patch("html", "a2", `{"html":"<p>SECRET 2</p>"}`)},
			[]live.Op{patch("artboards", "a2", `{"gone":null}`)}, false},
		{"database column", "db",
			[]live.Op{set("props", "p1", `{"at":"a0","name":"Note","type":"text"}`), set("props", "p2", `{"at":"a1","name":"Pay","type":"text"}`),
				set("rows", "r1", `{"at":"a0","title":"KEEP","p1":"x","p2":"SECRET"}`),
				set("views", "v1", `{"at":"a0","name":"All","type":"table","filters":[{"prop":"p2","op":"contains","val":"SECRET"}]}`)},
			[]live.Op{del("props", "p2")},
			[]live.Op{patch("rows", "r1", `{"p1":"y"}`)},
			[]live.Op{set("props", "p2", `{"at":"a1","name":"Pay","type":"text"}`)}, false},
		{"database column long deleted", "db",
			[]live.Op{set("props", "p1", `{"at":"a0","name":"Note","type":"text"}`), set("props", "p2", `{"at":"a1","name":"Pay","type":"text"}`), set("rows", "r1", `{"at":"a0","title":"KEEP","p2":"SECRET"}`)},
			[]live.Op{del("props", "p2")},
			[]live.Op{patch("rows", "r1", `{"p1":"y"}`)},
			[]live.Op{set("props", "p2", `{"at":"a1","name":"Pay","type":"text"}`)}, true},
		{"list on a deleted sheet column", "sheet",
			[]live.Op{set("tabs", "t1", `{"name":"One"}`), set("cols", "c1", `{"tab":"t1","at":"a0"}`), set("cols", "c2", `{"tab":"t1","at":"a1"}`), set("rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":"KEEP"}}`),
				set("validations", "v1", `{"tab":"t1","range":"{r:r1,c:c1}","list":["KEEP"]}`), set("validations", "v2", `{"tab":"t1","range":"{r:r1,c:c2}","list":["SECRET"]}`)},
			[]live.Op{set("cols", "c2", `{"tab":"t1","at":"a1","gone":1}`)},
			[]live.Op{set("validations", "v2", `{"tab":"t1","range":"{r:r1,c:c2}","list":["SECRET 2"]}`)},
			[]live.Op{set("cols", "c2", `{"tab":"t1","at":"a1"}`)}, false},
		{"list whose range gets a new column", "sheet",
			[]live.Op{set("tabs", "t1", `{"name":"One"}`), set("cols", "c1", `{"tab":"t1","at":"a0"}`), set("cols", "c2", `{"tab":"t1","at":"a1"}`), set("cols", "c3", `{"tab":"t1","at":"a3"}`), set("rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":"KEEP"}}`),
				set("validations", "v1", `{"tab":"t1","range":"{r:r1,c:c1}","list":["KEEP"]}`), set("validations", "v2", `{"tab":"t1","range":"{r:r1,c:c2}:{r:r1,c:c3}","list":["SECRET"]}`)},
			[]live.Op{set("cols", "c2", `{"tab":"t1","at":"a1","gone":1}`), set("cols", "c3", `{"tab":"t1","at":"a3","gone":1}`)},
			[]live.Op{patch("rows", "r1", `{"c1":{"in":"more"}}`)},
			[]live.Op{set("cols", "c4", `{"tab":"t1","at":"a2"}`)}, false},
		{"list whose range gets a moved column", "sheet",
			[]live.Op{set("tabs", "t1", `{"name":"One"}`), set("cols", "c1", `{"tab":"t1","at":"a0"}`), set("cols", "c2", `{"tab":"t1","at":"a1"}`), set("cols", "c3", `{"tab":"t1","at":"a3"}`), set("rows", "r1", `{"tab":"t1","at":"a0","c1":{"in":"KEEP"}}`),
				set("condfmts", "f1", `{"tab":"t1","range":"{r:r1,c:c1}","rule":"text","a":"KEEP","style":"red"}`), set("condfmts", "f2", `{"tab":"t1","range":"{r:r1,c:c2}:{r:r1,c:c3}","rule":"text","a":"SECRET","style":"red"}`)},
			[]live.Op{set("cols", "c2", `{"tab":"t1","at":"a1","gone":1}`), set("cols", "c3", `{"tab":"t1","at":"a3","gone":1}`)},
			[]live.Op{patch("rows", "r1", `{"c1":{"in":"more"}}`)},
			[]live.Op{patch("cols", "c1", `{"at":"a2"}`)}, false},
		{"form question", "form",
			[]live.Op{set("fields", "q1", `{"at":"a0","type":"choice","label":"Q","options":["SECRET","b"]}`), set("fields", "q2", `{"at":"a1","type":"text","label":"KEEP","show":{"if":[{"q":"q1","op":"is","v":"SECRET"}]}}`)},
			[]live.Op{del("fields", "q1")},
			[]live.Op{patch("fields", "q2", `{"help":"more"}`)},
			[]live.Op{set("fields", "q1", `{"at":"a0","type":"choice","label":"Q","options":["SECRET","b"]}`)}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, cfg := newTestApp(t)
			ctx := context.Background()
			owner := mustUser(t, a, "owner@example.com")
			var marker string
			for _, k := range pageKinds {
				if k.Name == c.kind {
					marker = k.Marker
				}
			}
			p, err := a.pages.Create(ctx, owner, "P", []pages.File{{Path: "index.html", Data: []byte(`<script src="` + marker + `"></script>`)}})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := a.pages.EnablePublicLink(ctx, owner, p.ID); err != nil {
				t.Fatal(err)
			}
			gen, err := a.pages.PublicLinkGen(ctx, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			write := func(ops []live.Op) {
				t.Helper()
				if _, err := a.liveSrv.Update(ctx, owner.ID, p.ID, c.kind, 100, func(int64, []live.Record) ([]live.Op, error) { return ops, nil }); err != nil {
					t.Fatal(err)
				}
			}
			srv := httptest.NewServer(a.handler)
			t.Cleanup(srv.Close)
			open := func(since string) (visitorStream, string) {
				t.Helper()
				tok := content.Sign(cfg.SigningKey, content.Token{PageID: p.ID, Version: 1, Public: true, LinkGen: gen, Exp: time.Now().Add(time.Hour)})
				ctx, stop := context.WithTimeout(ctx, 20*time.Second)
				t.Cleanup(stop)
				req, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/t/"+tok+"/_live/stream?since="+since, nil)
				req.Host = contentHost
				res, err := http.DefaultClient.Do(req)
				if err != nil || res.StatusCode != 200 {
					t.Fatalf("stream: %v %v", res, err)
				}
				t.Cleanup(func() { res.Body.Close() })
				v := visitorStream{t, bufio.NewReader(res.Body)}
				return v, v.next("hello")
			}
			check := func(where, body string, keep, secret bool) {
				t.Helper()
				if keep && !strings.Contains(body, "KEEP") || strings.Contains(body, "SECRET") != secret {
					t.Errorf("%s = %s", where, body)
				}
			}
			write(c.start)
			_, before := open("0")
			check("before", before, true, true)
			write(c.remove)
			if c.purge {
				if n, err := a.live.PurgeTombstones(ctx, time.Now().Add(time.Hour)); err != nil || n == 0 {
					t.Fatalf("purged %d, %v", n, err)
				}
			}
			v, hello := open("0")
			check("hello", hello, true, false)
			_, resumed := open("1")
			check("hello of a returning visitor", resumed, true, false)
			write(c.touch)
			check("a later change", v.next("batch"), false, false)
			write(c.undo)
			check("after the undo", v.next("batch"), true, true)
			_, back := open("1")
			check("hello after the undo", back, true, true)
		})
	}
}

func TestVisitorsAreNotToldOfDeletedThingsByOtherRoutes(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	owner := mustUser(t, a, "owner@example.com")
	page := func(title, marker string) string {
		t.Helper()
		p, err := a.pages.Create(ctx, owner, title, []pages.File{{Path: "index.html", Data: []byte(`<script src="` + marker + `"></script>`)}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.pages.EnablePublicLink(ctx, owner, p.ID); err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	write := func(id, kind string, ops ...live.Op) {
		t.Helper()
		if _, err := a.liveSrv.Update(ctx, owner.ID, id, kind, 100, func(int64, []live.Record) ([]live.Op, error) { return ops, nil }); err != nil {
			t.Fatal(err)
		}
	}
	set := func(coll, id, data string) live.Op {
		return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	ask := func(id, method, route, body string) string {
		t.Helper()
		gen, err := a.pages.PublicLinkGen(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		tok := content.Sign(cfg.SigningKey, content.Token{PageID: id, Version: 1, Public: true, Shell: true, LinkGen: gen, Exp: time.Now().Add(time.Hour)})
		r := httptest.NewRequest(method, "http://"+contentHost+"/t/"+tok+"/_live/"+route, strings.NewReader(body))
		w := httptest.NewRecorder()
		a.handler.ServeHTTP(w, r)
		if w.Code >= 300 {
			t.Fatalf("%s %s: %d %s", method, route, w.Code, w.Body)
		}
		return w.Body.String()
	}
	tells := func(what, body, word string, want bool) {
		t.Helper()
		if strings.Contains(body, word) != want {
			t.Errorf("%s = %s", what, body)
		}
	}
	const sheetMarker = "_rt/sheet@1.js"

	design, on := page("Design", "_rt/design@1.js"), true
	if _, err := a.pages.PatchPublicLinkOptions(ctx, owner, design, pages.LinkPatch{GuestComments: &on}); err != nil {
		t.Fatal(err)
	}
	board := `{"name":"S","kind":"web","x":0,"y":0,"w":300,"h":300`
	write(design, "design", set("artboards", "a1", board+"}"), set("html", "a1", `{"html":"<p>S</p>"}`))
	ask(design, "POST", "guest-comments", `{"name":"Guest","text":"SECRET","board":"a1","x":1,"y":1}`)
	tells("guest comments", ask(design, "GET", "guest-comments", ""), "SECRET", true)
	write(design, "design", set("artboards", "a1", board+`,"gone":1}`))
	tells("guest comments on a deleted artboard", ask(design, "GET", "guest-comments", ""), "SECRET", false)

	src, linked, dash := page("Source", sheetMarker), page("SECRET page", sheetMarker), page("Dash", "_rt/dashboard@1.js")
	write(src, "sheet", set("tabs", "t1", `{"name":"One"}`), set("tabs", "t2", `{"name":"SECRET"}`), set("cols", "c2", `{"tab":"t2","at":"a0"}`),
		set("rows", "r2", `{"tab":"t2","at":"a0","c2":{"in":"http://`+appHost+`/a/`+linked+`"}}`))
	write(dash, "dashboard", set("settings", "main", `{"public":1}`),
		set("cards", "k1", `{"type":"kpi","x":0,"y":0,"w":3,"h":2,"source":{"page":"`+src+`","kind":"sheet","range":"SECRET!A1:A2","agg":"sum"}}`))
	if err := a.pages.SetRefs(ctx, src, []string{linked}); err != nil {
		t.Fatal(err)
	}
	tells("linked titles", ask(src, "GET", "embeds", ""), "SECRET page", true)
	write(src, "sheet", set("tabs", "t2", `{"name":"SECRET","gone":1}`))
	tells("titles linked from a deleted tab", ask(src, "GET", "embeds", ""), "SECRET page", false)
	card := ask(dash, "GET", "computed", "")
	tells("a card on a deleted tab", card, "SECRET", false)
	tells("a card on a deleted tab", card, "Không đọc được nguồn dữ liệu", true)
}
