package doc

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func obj(t *testing.T, s string) map[string]json.RawMessage {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(s), &m); err != nil {
		t.Fatalf("bad test json %s: %v", s, err)
	}
	return m
}

func TestValidate(t *testing.T) {
	png := "data:image/png;base64,iVBORw0KGgo="
	long := strings.Repeat("a", MaxTextRunes+1)
	cases := []struct {
		name, coll, data string
		ok               bool
	}{
		{"paragraph", "blocks", `{"at":"a0","type":"paragraph","runs":[{"t":"Xin chào"}]}`, true},
		{"empty paragraph", "blocks", `{"at":"a0","type":"paragraph"}`, true},
		{"marks", "blocks", `{"at":"a0","type":"paragraph","runs":[{"t":"x","b":1,"i":1,"c":1,"a":"https://example.test/a"}]}`, true},
		{"mailto", "blocks", `{"at":"a0","type":"paragraph","runs":[{"t":"x","a":"mailto:a@example.test"}]}`, true},
		{"js link", "blocks", `{"at":"a0","type":"paragraph","runs":[{"t":"x","a":"javascript:alert(1)"}]}`, false},
		{"mark not 1", "blocks", `{"at":"a0","type":"paragraph","runs":[{"t":"x","b":2}]}`, false},
		{"unknown run key", "blocks", `{"at":"a0","type":"paragraph","runs":[{"t":"x","html":"<b>"}]}`, false},
		{"run without text", "blocks", `{"at":"a0","type":"paragraph","runs":[{"b":1}]}`, false},
		{"too long", "blocks", `{"at":"a0","type":"paragraph","runs":[{"t":"` + long + `"}]}`, false},
		{"bad key", "blocks", `{"at":"a00","type":"paragraph"}`, false},
		{"missing at", "blocks", `{"type":"paragraph"}`, false},
		{"unknown type", "blocks", `{"at":"a0","type":"html"}`, false},
		{"unknown field", "blocks", `{"at":"a0","type":"paragraph","html":"<p>"}`, false},
		{"null field", "blocks", `{"at":"a0","type":"paragraph","runs":null}`, false},
		{"heading", "blocks", `{"at":"a0","type":"heading","level":2,"runs":[{"t":"T"}]}`, true},
		{"heading 4", "blocks", `{"at":"a0","type":"heading","level":4}`, false},
		{"heading no level", "blocks", `{"at":"a0","type":"heading"}`, false},
		{"level on paragraph", "blocks", `{"at":"a0","type":"paragraph","level":1}`, false},
		{"check", "blocks", `{"at":"a0","type":"check","checked":1,"runs":[{"t":"Việc"}]}`, true},
		{"checked on bullet", "blocks", `{"at":"a0","type":"bullet","checked":1}`, false},
		{"code", "blocks", `{"at":"a0","type":"code","runs":[{"t":"a := 1\nb"}]}`, true},
		{"code lang", "blocks", `{"at":"a0","type":"code","lang":"c++","runs":[{"t":"a"}]}`, true},
		{"code lang markup", "blocks", `{"at":"a0","type":"code","lang":"<b>"}`, false},
		{"code lang long", "blocks", `{"at":"a0","type":"code","lang":"` + strings.Repeat("a", 31) + `"}`, false},
		{"code lang number", "blocks", `{"at":"a0","type":"code","lang":3}`, false},
		{"callout", "blocks", `{"at":"a0","type":"quote","tone":"danger","runs":[{"t":"Dừng"}]}`, true},
		{"callout tone", "blocks", `{"at":"a0","type":"quote","tone":"red"}`, false},
		{"folding", "blocks", `{"at":"a0","type":"heading","level":1,"fold":"closed"}`, true},
		{"folding state", "blocks", `{"at":"a0","type":"heading","level":1,"fold":"half"}`, false},
		{"callout retyped by an old tab", "blocks", `{"at":"a0","type":"paragraph","tone":"tip","runs":[{"t":"x"}]}`, true},
		{"folding heading retyped by an old tab", "blocks", `{"at":"a0","type":"bullet","fold":"open"}`, true},
		{"code retyped by an old tab", "blocks", `{"at":"a0","type":"quote","lang":"go"}`, true},
		{"tone on a divider", "blocks", `{"at":"a0","type":"divider","tone":"tip"}`, false},
		{"table", "blocks", `{"at":"a0","type":"table","rows":[[[{"t":"A"}],[]],[[{"t":"1","b":1}],[{"t":"2"}]]]}`, true},
		{"table no rows", "blocks", `{"at":"a0","type":"table","rows":[]}`, false},
		{"table bad cell", "blocks", `{"at":"a0","type":"table","rows":[[[{"t":"A","a":"ftp://x"}]]]}`, false},
		{"runs on table", "blocks", `{"at":"a0","type":"table","rows":[[[]]],"runs":[{"t":"x"}]}`, false},
		{"image", "blocks", `{"at":"a0","type":"image","src":"` + png + `","alt":"Sơ đồ"}`, true},
		{"image http", "blocks", `{"at":"a0","type":"image","src":"https://example.test/a.png"}`, false},
		{"image too big", "blocks", `{"at":"a0","type":"image","src":"data:image/png;base64,` + strings.Repeat("A", 210<<10) + `"}`, false},
		{"divider", "blocks", `{"at":"a0","type":"divider"}`, true},
		{"divider runs", "blocks", `{"at":"a0","type":"divider","runs":[{"t":"x"}]}`, false},
		{"embed", "blocks", `{"at":"a0","type":"embed","page":"0a1b2c3d-0000-4000-8000-00000000000a"}`, true},
		{"embed chart", "blocks", `{"at":"a0","type":"embed","page":"0a1b2c3d-0000-4000-8000-00000000000a","chart":"c1:x2"}`, true},
		{"embed no page", "blocks", `{"at":"a0","type":"embed"}`, false},
		{"embed bad page", "blocks", `{"at":"a0","type":"embed","page":"../etc"}`, false},
		{"embed bad chart", "blocks", `{"at":"a0","type":"embed","page":"0a1b2c3d-0000-4000-8000-00000000000a","chart":"a b"}`, false},
		{"embed runs", "blocks", `{"at":"a0","type":"embed","page":"0a1b2c3d-0000-4000-8000-00000000000a","runs":[{"t":"x"}]}`, false},
		{"page link run", "blocks", `{"at":"a0","type":"paragraph","runs":[{"t":"Trang","a":"https://app.example.test/a/0a1b2c3d-0000-4000-8000-00000000000a"}]}`, true},
		{"comment", "comments", `{"block":"b1","text":"Sửa @an","by":"An","uid":3,"at":5}`, true},
		{"reply", "comments", `{"block":"b1","parent":"c1","text":"Ok","by":"An","uid":3,"at":5}`, true},
		{"comment empty", "comments", `{"block":"b1","text":"  ","by":"An","uid":3,"at":5}`, false},
		{"comment no block", "comments", `{"text":"x","by":"An","uid":3,"at":5}`, false},
		{"comment flag", "comments", `{"block":"b1","text":"x","by":"An","uid":3,"at":5,"resolved":2}`, false},
		{"other coll", "elements", `{}`, false},
	}
	for _, c := range cases {
		err := Validate(c.coll, "b1", obj(t, c.data))
		if (err == nil) != c.ok {
			t.Errorf("%s: err = %v, want ok %v", c.name, err, c.ok)
		}
	}
	if Kind.MaxRecordBytes <= 210<<10 {
		t.Errorf("record cap %d leaves no room for a full image block", Kind.MaxRecordBytes)
	}
}

func TestStampComments(t *testing.T) {
	now := time.Unix(1765000000, 0)
	an := live.Author{ID: 3, Name: "An"}
	op := live.Op{Op: "set", Coll: "comments", ID: "c1"}
	got, err := Stamp(an, op, nil, obj(t, `{"block":"b1","text":"Hi","by":"Giả","uid":99,"at":1}`), now)
	if err != nil {
		t.Fatal(err)
	}
	if string(got["by"]) != `"An"` || string(got["uid"]) != "3" || string(got["at"]) != "1765000000" {
		t.Fatalf("stamped = %v", got)
	}
	moved := obj(t, `{"block":"b2","text":"Hi","by":"An","uid":3,"at":1765000000}`)
	if _, err := Stamp(an, live.Op{Op: "patch", Coll: "comments", ID: "c1"}, got, moved, now); err == nil {
		t.Error("moving a comment to another block allowed")
	}
	other := live.Author{ID: 4, Name: "Bình"}
	edited := obj(t, `{"block":"b1","text":"Đổi","by":"An","uid":3,"at":1765000000}`)
	if _, err := Stamp(other, live.Op{Op: "patch", Coll: "comments", ID: "c1"}, got, edited, now); err == nil {
		t.Error("another member edited the comment text")
	}
	resolved := obj(t, `{"block":"b1","text":"Hi","by":"An","uid":3,"at":1765000000,"resolved":1}`)
	if _, err := Stamp(other, live.Op{Op: "patch", Coll: "comments", ID: "c1"}, got, resolved, now); err != nil {
		t.Errorf("resolve by another member: %v", err)
	}
	blk := obj(t, `{"at":"a0","type":"paragraph","by":"x"}`)
	if m, err := Stamp(other, live.Op{Op: "set", Coll: "blocks", ID: "b1"}, nil, blk, now); err != nil || string(m["by"]) != `"x"` {
		t.Errorf("blocks pass through: %v, %v", m, err)
	}
	if _, err := Stamp(other, live.Op{Op: "delete", Coll: "blocks", ID: "b1"}, blk, nil, now); err != nil {
		t.Errorf("block delete: %v", err)
	}
}

func TestPrivateComments(t *testing.T) {
	if !slices.Contains(Kind.Private, "comments") || slices.Contains(Kind.Private, "blocks") {
		t.Errorf("private = %v", Kind.Private)
	}
	if Kind.Name != "doc" || Kind.Marker != "_rt/doc@1.js" || Kind.Label != "Tài liệu" || Kind.SeedFile != "doc.json" {
		t.Errorf("kind = %+v", Kind)
	}
}

func rec(coll, id, data string) live.Record {
	return live.Record{Coll: coll, ID: id, Data: json.RawMessage(data)}
}

func TestLoadOrderAndThreads(t *testing.T) {
	recs := []live.Record{
		rec("blocks", "b2", `{"at":"a1","type":"paragraph","runs":[{"t":"hai"}]}`),
		rec("blocks", "b1", `{"at":"a0","type":"heading","level":1,"runs":[{"t":"Một"}]}`),
		rec("blocks", "a9", `{"at":"a1","type":"paragraph","runs":[{"t":"tie"}]}`),
		{Coll: "blocks", ID: "b3", Deleted: true},
		rec("comments", "c1", `{"block":"b1","text":"Gốc","uid":3,"at":2}`),
		rec("comments", "c2", `{"block":"b1","parent":"c1","text":"Trả lời","uid":4,"at":3}`),
		rec("comments", "c3", `{"block":"b3","text":"Khối đã xoá","uid":3,"at":1}`),
		rec("comments", "c4", `{"block":"b2","text":"Đã gỡ","uid":3,"at":1,"gone":1}`),
	}
	d := Load(recs)
	var ids []string
	for _, b := range d.Blocks() {
		ids = append(ids, b.ID)
	}
	if strings.Join(ids, ",") != "b1,a9,b2" {
		t.Errorf("order = %v", ids)
	}
	th := d.Threads()
	if len(th) != 1 || th[0].ID != "c1" || len(th[0].Replies) != 1 || th[0].Replies[0].ID != "c2" {
		t.Errorf("threads = %+v", th)
	}
}

func TestText(t *testing.T) {
	recs := []live.Record{
		rec("blocks", "b1", `{"at":"a0","type":"heading","level":1,"runs":[{"t":"Biên "},{"t":"bản","b":1}]}`),
		rec("blocks", "b2", `{"at":"a1","type":"table","rows":[[[{"t":"Ô một"}],[{"t":"Ô hai"}]]]}`),
		rec("blocks", "b3", `{"at":"a2","type":"image","src":"data:image/png;base64,AAAA","alt":"Ảnh nhóm"}`),
		rec("comments", "c1", `{"block":"b1","text":"Góp ý","uid":3,"at":2}`),
	}
	if got, want := Text(recs), "Biên bản Ô một Ô hai Ảnh nhóm Góp ý"; got != want {
		t.Errorf("text = %q, want %q", got, want)
	}
	if Kind.Text == nil {
		t.Error("Kind.Text not set")
	}
}

func TestParseSeed(t *testing.T) {
	ops, err := ParseSeed(nil)
	if err != nil || len(ops) != 1 || ops[0].Coll != "blocks" {
		t.Fatalf("empty seed = %v, %v", ops, err)
	}
	if err := Validate("blocks", ops[0].ID, obj(t, string(ops[0].Data))); err != nil {
		t.Errorf("default block invalid: %v", err)
	}
	ops, err = ParseSeed([]byte(`{"markdown":"# Tiêu đề\n\n- một\n- hai"}`))
	if err != nil || len(ops) != 3 {
		t.Fatalf("seed = %v, %v", ops, err)
	}
	prev := ""
	for _, o := range ops {
		m := obj(t, string(o.Data))
		if err := Validate("blocks", o.ID, m); err != nil {
			t.Errorf("seed block %s: %v", o.ID, err)
		}
		at := str(m["at"])
		if at <= prev {
			t.Errorf("keys not increasing: %q after %q", at, prev)
		}
		prev = at
	}
	if _, err := ParseSeed([]byte(`{bad`)); err != nil {
		t.Errorf("broken seed should fall back: %v", err)
	}
}

func TestMarkerDetection(t *testing.T) {
	markers := live.Markers([]live.Kind{live.Board, sheet.Kind, design.Kind, Kind})
	for shell, want := range map[string]string{
		`<script src="_rt/docs@1.js"></script>`: "",
		`<script src="_rt/live@1.js"></script><script src="_rt/sheet-engine@1.js"></script><script src="_rt/doc-edit@1.js"></script><script src="_rt/design-comments@1.js"></script><script src="_rt/doc@1.js"></script>`: "doc",
	} {
		if got := pages.LiveKind([]pages.File{{Path: "index.html", Data: []byte(shell)}}, markers); got != want {
			t.Errorf("LiveKind(%q) = %q, want %q", shell, got, want)
		}
	}
}
