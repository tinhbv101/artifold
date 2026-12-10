package design

import (
	"encoding/json"
	"slices"
	"testing"

	"teampages/internal/live"
)

// applyOps turns set ops into records, as a fresh store would.
func applyOps(t *testing.T, ops []live.Op) []live.Record {
	t.Helper()
	var out []live.Record
	for i, o := range ops {
		if o.Op != "set" {
			t.Fatalf("seed op %d is %s", i, o.Op)
		}
		if err := Validate(o.Coll, o.ID, obj(t, string(o.Data))); err != nil {
			t.Fatalf("seed op %s/%s invalid: %v", o.Coll, o.ID, err)
		}
		out = append(out, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data, Seq: int64(i + 1)})
	}
	return out
}

func TestSeedDesign(t *testing.T) {
	ops, err := ParseSeed([]byte(`{"artboards":[
		{"name":"Trang chủ","html":"<h1>Xin chào</h1>","start":1},
		{"name":"Điện thoại","kind":"mobile","html":"<p>m</p>"},
		{"kind":"slide","x":5000,"y":10,"w":800,"h":600,"html":""}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := Check(func(coll string) ([]live.Record, error) {
		var out []live.Record
		for _, r := range applyOps(t, ops) {
			if r.Coll == coll {
				out = append(out, r)
			}
		}
		return out, nil
	}, ops); err != nil {
		t.Fatalf("seed fails Check: %v", err)
	}
	d := Load(applyOps(t, ops))
	abs := d.Artboards()
	if len(abs) != 3 {
		t.Fatalf("artboards = %+v", abs)
	}
	a, b, c := abs[0], abs[1], abs[2]
	if a.Name != "Trang chủ" || a.Kind != "web" || a.W != 1440 || a.H != 900 || a.X != 0 || !a.Start {
		t.Fatalf("first = %+v", a)
	}
	if b.Kind != "mobile" || b.W != 390 || b.H != 844 || b.X != 1440+Gap || b.Start {
		t.Fatalf("second = %+v", b)
	}
	if c.Name != "Màn hình 3" || c.X != 5000 || c.Y != 10 || c.W != 800 || c.H != 600 {
		t.Fatalf("third = %+v", c)
	}
	if html, seq := d.HTML(a.ID); html != "<h1>Xin chào</h1>" || seq == 0 {
		t.Fatalf("html = %q, %d", html, seq)
	}

	for _, in := range [][]byte{nil, []byte(`{nope`), []byte(`{"artboards":[]}`), []byte(`{"artboards":[{"name":"A"},{"w":"rộng"}]}`)} {
		ops, err := ParseSeed(in)
		if err != nil {
			t.Fatal(err)
		}
		abs := Load(applyOps(t, ops)).Artboards()
		if len(abs) != 1 || abs[0].Name != "Màn hình 1" || abs[0].Kind != "web" || abs[0].W != 1440 {
			t.Fatalf("default for %q = %+v", in, abs)
		}
	}
}

func TestLoadDesign(t *testing.T) {
	var rs []live.Record
	rs = append(rs, recs("meta", "design", `{"v":1,"title":"T","order":["a3","gone","a1"]}`)...)
	rs = append(rs, recs("artboards",
		"a1", `{"name":"Một","kind":"web","x":0,"y":0,"w":10,"h":10}`,
		"a2", `{"name":"Hai","kind":"web","x":500,"y":0,"w":10,"h":10}`,
		"a4", `{"name":"Hai","kind":"web","x":100,"y":0,"w":10,"h":10}`,
		"a3", `{"name":"Ba","kind":"slide","x":0,"y":0,"w":10,"h":10,"start":1}`,
		"gone", `{"name":"Mất","kind":"web","x":0,"y":0,"w":10,"h":10,"gone":1}`)...)
	rs = append(rs, recs("html", "a1", `{"html":"<p>1</p>"}`)...)
	rs[len(rs)-1].Seq = 42
	rs = append(rs, recs("comments",
		"c1", `{"board":"a1","x":0,"y":0,"text":"mở","by":"An","uid":3,"at":10}`,
		"c2", `{"board":"a1","x":0,"y":0,"text":"đóng","by":"An","uid":3,"at":5,"resolved":1}`,
		"c3", `{"board":"a1","parent":"c1","text":"trả lời","by":"Bình","uid":4,"at":11}`,
		"c4", `{"board":"a1","parent":"c1","text":"xoá","by":"Bình","uid":4,"at":12,"gone":1}`,
		"c5", `{"board":"a1","x":0,"y":0,"text":"xoá","by":"An","uid":3,"at":1,"gone":1}`)...)
	rs = append(rs, live.Record{Coll: "artboards", ID: "dead", Deleted: true})
	d := Load(rs)
	if d.Title() != "T" {
		t.Fatalf("title = %q", d.Title())
	}
	var ids []string
	for _, a := range d.Artboards() {
		ids = append(ids, a.ID)
	}
	if !slices.Equal(ids, []string{"a3", "a1", "a4", "a2"}) {
		t.Fatalf("order = %v", ids)
	}
	if got := d.ByName("Hai"); len(got) != 2 {
		t.Fatalf("ByName = %+v", got)
	}
	if _, ok := d.ByID("gone"); ok {
		t.Fatal("gone artboard found")
	}
	if a, ok := d.ByID("a3"); !ok || a.Kind != "slide" || !a.Start {
		t.Fatalf("ByID = %+v", a)
	}
	if html, seq := d.HTML("a1"); html != "<p>1</p>" || seq != 42 {
		t.Fatalf("HTML = %q %d", html, seq)
	}
	if html, seq := d.HTML("a2"); html != "" || seq != 0 {
		t.Fatalf("missing HTML = %q %d", html, seq)
	}
	all := d.Threads(false)
	if len(all) != 2 || all[0].ID != "c1" || all[1].ID != "c2" || !all[1].Resolved {
		t.Fatalf("threads = %+v", all)
	}
	if len(all[0].Replies) != 1 || all[0].Replies[0].Text != "trả lời" || all[0].Replies[0].UID != 4 {
		t.Fatalf("replies = %+v", all[0].Replies)
	}
	if open := d.Threads(true); len(open) != 1 || open[0].ID != "c1" || open[0].By != "An" || open[0].At != 10 {
		t.Fatalf("open = %+v", open)
	}
	if _, err := json.Marshal(all); err != nil {
		t.Fatal(err)
	}
}
