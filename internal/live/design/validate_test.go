package design

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"teampages/internal/live"
)

func obj(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad test json %s: %v", s, err)
	}
	return m
}

func htmlRec(t *testing.T, n int) string {
	t.Helper()
	b, err := json.Marshal(map[string]string{"html": strings.Repeat("x", n)})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestValidateDesign(t *testing.T) {
	long := strings.Repeat("ệ", 4001)
	cases := []struct {
		name, coll, id, data string
		ok                   bool
	}{
		{"meta", "meta", "design", `{"v":1,"title":"Trang chủ","order":["a1","a2"]}`, true},
		{"meta other id", "meta", "x", `{"v":1,"title":"","order":[]}`, false},
		{"meta v2", "meta", "design", `{"v":2,"title":"","order":[]}`, false},
		{"meta dup order", "meta", "design", `{"v":1,"title":"","order":["a","a"]}`, false},
		{"meta unknown field", "meta", "design", `{"v":1,"title":"","order":[],"x":1}`, false},
		{"artboard", "artboards", "a1", `{"name":"Trang chủ","kind":"web","x":0,"y":-40.5,"w":1440,"h":900}`, true},
		{"artboard start gone", "artboards", "a1", `{"name":"A","kind":"slide","x":0,"y":0,"w":1920,"h":1080,"start":1,"gone":1}`, true},
		{"unknown kind", "artboards", "a1", `{"name":"A","kind":"tablet","x":0,"y":0,"w":10,"h":10}`, false},
		{"w 0", "artboards", "a1", `{"name":"A","kind":"web","x":0,"y":0,"w":0,"h":10}`, false},
		{"h 10001", "artboards", "a1", `{"name":"A","kind":"doc","x":0,"y":0,"w":1200,"h":10001}`, false},
		{"w string", "artboards", "a1", `{"name":"A","kind":"web","x":0,"y":0,"w":"1","h":10}`, false},
		{"no name", "artboards", "a1", `{"name":"","kind":"web","x":0,"y":0,"w":1,"h":1}`, false},
		{"missing x", "artboards", "a1", `{"name":"A","kind":"web","y":0,"w":1,"h":1}`, false},
		{"start 2", "artboards", "a1", `{"name":"A","kind":"web","x":0,"y":0,"w":1,"h":1,"start":2}`, false},
		{"artboard unknown field", "artboards", "a1", `{"name":"A","kind":"web","x":0,"y":0,"w":1,"h":1,"z":1}`, false},
		{"null field", "artboards", "a1", `{"name":"A","kind":"web","x":0,"y":0,"w":1,"h":1,"start":null}`, false},
		{"html 700 KB", "html", "a1", htmlRec(t, MaxHTMLBytes), true},
		{"html 700 KB + 1", "html", "a1", htmlRec(t, MaxHTMLBytes+1), false},
		{"html not string", "html", "a1", `{"html":1}`, false},
		{"html extra", "html", "a1", `{"html":"","css":""}`, false},
		{"comment", "comments", "c1", `{"board":"a1","x":0.5,"y":1,"text":"Sửa nút","by":"An","uid":3,"at":1765000000}`, true},
		{"reply", "comments", "c2", `{"board":"a1","parent":"c1","text":"Ok","by":"An","uid":3,"at":1765000000}`, true},
		{"resolved", "comments", "c1", `{"board":"a1","x":0,"y":0,"text":"a","by":"An","uid":3,"at":1,"resolved":1}`, true},
		{"reply with pin", "comments", "c2", `{"board":"a1","parent":"c1","x":0,"y":0,"text":"Ok","by":"An","uid":3,"at":1}`, false},
		{"resolved reply", "comments", "c2", `{"board":"a1","parent":"c1","text":"Ok","by":"An","uid":3,"at":1,"resolved":1}`, false},
		{"pin missing", "comments", "c1", `{"board":"a1","text":"a","by":"An","uid":3,"at":1}`, false},
		{"pin out of range", "comments", "c1", `{"board":"a1","x":1.1,"y":0,"text":"a","by":"An","uid":3,"at":1}`, false},
		{"comment 4001 chars", "comments", "c1", `{"board":"a1","x":0,"y":0,"text":"` + long + `","by":"An","uid":3,"at":1}`, false},
		{"comment 4000 chars", "comments", "c1", `{"board":"a1","x":0,"y":0,"text":"` + long[len("ệ"):] + `","by":"An","uid":3,"at":1}`, true},
		{"empty text", "comments", "c1", `{"board":"a1","x":0,"y":0,"text":"  ","by":"An","uid":3,"at":1}`, false},
		{"no uid", "comments", "c1", `{"board":"a1","x":0,"y":0,"text":"a","by":"An","at":1}`, false},
		{"self parent", "comments", "c1", `{"board":"a1","parent":"c1","text":"a","by":"An","uid":3,"at":1}`, false},
		{"unknown coll", "frames", "f1", `{}`, false},
	}
	for _, c := range cases {
		err := Validate(c.coll, c.id, obj(t, c.data))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

// Realistic markup with quotes and Vietnamese stays under the 1 MB record cap at the 700 KB text limit.
func TestHTMLRecordUnder1MB(t *testing.T) {
	unit := `<p class="tiêu-đề" data-x="1">Xin chào thế giới, đây là "trích dẫn"</p>`
	s := strings.Repeat(unit, MaxHTMLBytes/len(unit)+1)[:MaxHTMLBytes]
	for !strings.HasSuffix(s, ">") && len(s) > 0 { // keep valid UTF-8
		s = s[:len(s)-1]
	}
	d := map[string]json.RawMessage{"html": mustJSON(t, s)}
	if err := Validate("html", "a1", d); err != nil {
		t.Fatal(err)
	}
	b, err := Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) >= Kind.MaxRecordBytes || Kind.MaxRecordBytes != 1<<20 {
		t.Fatalf("record = %d bytes, cap %d", len(b), Kind.MaxRecordBytes)
	}
}

func mustJSON(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func recs(coll string, kv ...string) []live.Record {
	var out []live.Record
	for i := 0; i < len(kv); i += 2 {
		out = append(out, live.Record{Coll: coll, ID: kv[i], Data: json.RawMessage(kv[i+1])})
	}
	return out
}

func TestCheckRefs(t *testing.T) {
	state := map[string][]live.Record{
		"artboards": recs("artboards", "a1", `{"name":"A"}`, "a2", `{"name":"B","gone":1}`),
		"html":      recs("html", "a1", `{"html":""}`),
		"comments": recs("comments", "c1", `{"board":"a1","x":0,"y":0}`, "c2", `{"board":"a1","parent":"c1"}`,
			"c3", `{"board":"a2","x":0,"y":0}`),
		"meta": recs("meta", "design", `{"v":1,"title":"","order":["a1","a2"]}`),
	}
	read := func(coll string) ([]live.Record, error) { return state[coll], nil }
	set := func(coll, id, data string) live.Op {
		return live.Op{Op: "set", Coll: coll, ID: id, Data: json.RawMessage(data)}
	}
	cases := []struct {
		name string
		ops  []live.Op
		ok   bool
	}{
		{"html of artboard", []live.Op{set("html", "a1", "")}, true},
		{"html of gone artboard", []live.Op{set("html", "a2", "")}, true},
		{"html without artboard", []live.Op{set("html", "zz", "")}, false},
		{"comment on board", []live.Op{set("comments", "c1", "")}, true},
		{"comment on gone board", []live.Op{set("comments", "c3", "")}, true},
		{"reply", []live.Op{set("comments", "c2", "")}, true},
		{"meta order", []live.Op{set("meta", "design", "")}, true},
		{"artboard patch", []live.Op{set("artboards", "a1", "")}, true},
		{"html delete of live artboard", []live.Op{{Op: "delete", Coll: "html", ID: "a1"}}, false},
		{"html delete of gone artboard", []live.Op{{Op: "delete", Coll: "html", ID: "a2"}}, true},
		{"html delete with its artboard", []live.Op{{Op: "delete", Coll: "html", ID: "zz"}}, true},
		// The store skips patches on records that are gone, so Check lets them through.
		{"patch skipped comment", []live.Op{{Op: "patch", Coll: "comments", ID: "dropped"}}, true},
		{"patch skipped html", []live.Op{{Op: "patch", Coll: "html", ID: "zz"}}, true},
	}
	for _, c := range cases {
		if err := Check(read, c.ops); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}

	bad := func(name string, mutate func(), op live.Op) {
		t.Helper()
		saved := map[string][]live.Record{}
		for k, v := range state {
			saved[k] = v
		}
		mutate()
		err := Check(read, []live.Op{op})
		var refused *live.RefusedError
		if !errors.As(err, &refused) || len(refused.IDs) != 1 || refused.IDs[0] != op.ID {
			t.Errorf("%s: err = %v, want refused for %s", name, err, op.ID)
		}
		state = saved
	}
	bad("comment on missing board", func() {
		state["comments"] = append(recs("comments", "c9", `{"board":"zz","x":0,"y":0}`), state["comments"]...)
	}, set("comments", "c9", ""))
	bad("reply to a reply", func() {
		state["comments"] = append(recs("comments", "c9", `{"board":"a1","parent":"c2"}`), state["comments"]...)
	}, set("comments", "c9", ""))
	bad("reply on other board", func() {
		state["comments"] = append(recs("comments", "c9", `{"board":"a2","parent":"c1"}`), state["comments"]...)
	}, set("comments", "c9", ""))
	bad("reply to missing", func() {
		state["comments"] = append(recs("comments", "c9", `{"board":"a1","parent":"nope"}`), state["comments"]...)
	}, set("comments", "c9", ""))
	bad("order with unknown id", func() {
		state["meta"] = recs("meta", "design", `{"v":1,"title":"","order":["a1","zz"]}`)
	}, set("meta", "design", ""))
	// A hard-deleted artboard must take its html, comments and order entry with it.
	bad("artboard deleted alone", func() {
		state["artboards"] = recs("artboards", "a2", `{"name":"B","gone":1}`)
	}, live.Op{Op: "delete", Coll: "artboards", ID: "a1"})
	bad("thread deleted under a reply", func() {
		state["comments"] = recs("comments", "c2", `{"board":"a1","parent":"c1"}`)
	}, live.Op{Op: "delete", Coll: "comments", ID: "c1"})

	// The full cascade passes.
	state = map[string][]live.Record{
		"artboards": recs("artboards", "a1", `{"name":"A"}`),
		"meta":      recs("meta", "design", `{"v":1,"title":"","order":["a1"]}`),
	}
	ops := []live.Op{{Op: "delete", Coll: "artboards", ID: "a2"}, {Op: "delete", Coll: "html", ID: "a2"},
		{Op: "delete", Coll: "comments", ID: "c3"}, set("meta", "design", "")}
	if err := Check(read, ops); err != nil {
		t.Fatalf("cascade: %v", err)
	}
}

// Escape-heavy HTML under 700 KB is refused by Validate with its own message, before the store's generic cap.
func TestHTMLEncodedCap(t *testing.T) {
	d := map[string]json.RawMessage{"html": mustJSON(t, strings.Repeat(`"`, 600<<10))}
	if err := Validate("html", "a1", d); err == nil || !strings.Contains(err.Error(), "mã hoá") {
		t.Fatalf("err = %v", err)
	}
}

func TestValidateComponents(t *testing.T) {
	rec := func(name string, html, css int) string {
		b, err := json.Marshal(map[string]string{"name": name, "html": strings.Repeat("x", html), "css": strings.Repeat("y", css)})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	cases := []struct {
		name, data string
		ok         bool
	}{
		{"master", `{"name":"Nút chính","html":"<button data-slot=\"label\">Mua</button>","css":"button{color:red}"}`, true},
		{"no css", `{"name":"Thẻ","html":"<div></div>"}`, true},
		{"html at cap", rec("A", MaxComponentHTMLBytes, 0), true},
		{"html over cap", rec("A", MaxComponentHTMLBytes+1, 0), false},
		{"css at cap", rec("A", 1, MaxComponentCSSBytes), true},
		{"css over cap", rec("A", 1, MaxComponentCSSBytes+1), false},
		{"empty name", `{"name":"  ","html":"<p></p>"}`, false},
		{"long name", rec(strings.Repeat("ệ", 101), 1, 0), false},
		{"no html", `{"name":"A"}`, false},
		{"html not string", `{"name":"A","html":1}`, false},
		{"css not string", `{"name":"A","html":"","css":[]}`, false},
		{"unknown field", `{"name":"A","html":"","x":1}`, false},
	}
	for _, c := range cases {
		if err := Validate("components", "k1", obj(t, c.data)); (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
}

func TestLoadComponents(t *testing.T) {
	d := Load(append(recs("components",
		"k2", `{"name":"Thẻ","html":"<div data-slot=\"t\">a</div>","css":".c{}"}`,
		"k1", `{"name":"Nút","html":"<button>b</button>"}`),
		live.Record{Coll: "components", ID: "k3", Data: json.RawMessage(`{"name":"Xoá","html":""}`), Deleted: true}))
	got := d.Components()
	if len(got) != 2 || got[0].ID != "k1" || got[0].Name != "Nút" || got[0].CSS != "" || got[1].ID != "k2" || got[1].CSS != ".c{}" || got[1].HTML != `<div data-slot="t">a</div>` {
		t.Fatalf("components = %+v", got)
	}
}
