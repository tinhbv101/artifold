package mcpserver

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live"
	"teampages/internal/pages"
)

const designShell = `<link rel="stylesheet" href="_rt/design@1.css"><script src="_rt/live@1.js" defer></script>` +
	`<script src="_rt/design-edit@1.js" defer></script><script src="_rt/design-comments@1.js" defer></script><script src="_rt/design-text@1.js" defer></script><script src="_rt/design@1.js" defer></script><div id="design"></div>`

// designPage publishes a design page (seeded with one web artboard a1 "Màn hình 1") shared with an editor and a viewer.
func designPage(t *testing.T, e *env) (oKey, edKey, vKey, id string) {
	t.Helper()
	owner, oKey := e.user(t, "a@example.com")
	_, edKey = e.user(t, "editor@example.com")
	_, vKey = e.user(t, "viewer@example.com")
	var pub PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "Thiết kế web", Files: site(designShell)}, &pub)
	for email, role := range map[string]pages.Role{"editor@example.com": pages.RoleEdit, "viewer@example.com": pages.RoleView} {
		if err := e.pages.SetShare(context.Background(), owner, pub.ID, email, role); err != nil {
			t.Fatal(err)
		}
	}
	return oKey, edKey, vKey, pub.ID
}

func dRead(t *testing.T, cs *mcp.ClientSession, in DesignReadIn) DesignReadOut {
	t.Helper()
	var out DesignReadOut
	mustCall(t, cs, "design_read", in, &out)
	return out
}

func dWrite(t *testing.T, cs *mcp.ClientSession, id string, ops ...DesignOp) DesignWriteOut {
	t.Helper()
	var out DesignWriteOut
	mustCall(t, cs, "design_write", DesignWriteIn{ID: id, Ops: ops}, &out)
	return out
}

func names(abs []DesignArtboardOut) []string {
	out := []string{}
	for _, a := range abs {
		out = append(out, a.Name)
	}
	return out
}

func byName(t *testing.T, abs []DesignArtboardOut, name string) DesignArtboardOut {
	t.Helper()
	for _, a := range abs {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("no artboard %q in %v", name, names(abs))
	return DesignArtboardOut{}
}

func ptr[T any](v T) *T { return &v }

func TestDesignWriteAddUpdate(t *testing.T) {
	e := newEnv(t)
	_, edKey, _, id := designPage(t, e)
	es := e.session(t, edKey)

	rd := dRead(t, es, DesignReadIn{ID: id})
	if rd.Title != "Thiết kế web" || rd.Seq != 1 || !slices.Equal(names(rd.Artboards), []string{"Màn hình 1"}) || rd.Threads == nil || rd.EditorsOnline == nil {
		t.Fatalf("first read = %+v", rd)
	}
	// Adds line up right of the rightmost artboard; a later op in the same call finds an added artboard by name.
	out := dWrite(t, es, id,
		DesignOp{Add: &DesignAdd{Name: "Trang chủ", HTML: "<h1>A</h1>"}},
		DesignOp{Add: &DesignAdd{Name: "Điện thoại", Kind: "mobile", HTML: "<h1>B</h1>"}},
		DesignOp{Update: &DesignUpdate{Artboard: "Điện thoại", Y: ptr(50.0)}},
	)
	if len(out.IDs) != 2 || !live.ValidID(out.IDs[0]) || out.IDs[0] == out.IDs[1] {
		t.Fatalf("ids = %v", out.IDs)
	}
	rd = dRead(t, es, DesignReadIn{ID: id})
	home, phone := byName(t, rd.Artboards, "Trang chủ"), byName(t, rd.Artboards, "Điện thoại")
	if home.ID != out.IDs[0] || home.Kind != "web" || home.X != 1520 || home.Y != 0 || home.W != 1440 || home.H != 900 {
		t.Fatalf("home = %+v", home)
	}
	if phone.Kind != "mobile" || phone.X != 1520+1440+80 || phone.Y != 50 || phone.W != 390 || phone.H != 844 {
		t.Fatalf("phone = %+v", phone)
	}
	if !slices.Equal(names(rd.Artboards), []string{"Màn hình 1", "Trang chủ", "Điện thoại"}) {
		t.Fatalf("order = %v", names(rd.Artboards))
	}

	// Rename, resize and start; a later start moves it; order; soft delete.
	dWrite(t, es, id, DesignOp{Update: &DesignUpdate{Artboard: home.ID, Name: ptr("Home"), W: ptr(1000.0), Start: ptr(1)}})
	dWrite(t, es, id,
		DesignOp{Update: &DesignUpdate{Artboard: "Màn hình 1", Start: ptr(1)}},
		DesignOp{Order: []string{"Điện thoại", "Home"}},
	)
	rd = dRead(t, es, DesignReadIn{ID: id})
	if !slices.Equal(names(rd.Artboards), []string{"Điện thoại", "Home", "Màn hình 1"}) {
		t.Fatalf("order = %v", names(rd.Artboards))
	}
	if h := byName(t, rd.Artboards, "Home"); h.W != 1000 || h.Start {
		t.Fatalf("home = %+v", h)
	}
	if !byName(t, rd.Artboards, "Màn hình 1").Start {
		t.Fatalf("start not moved: %+v", rd.Artboards)
	}
	dWrite(t, es, id, DesignOp{Delete: "Màn hình 1"})
	if rd = dRead(t, es, DesignReadIn{ID: id}); !slices.Equal(names(rd.Artboards), []string{"Điện thoại", "Home"}) {
		t.Fatalf("after delete = %v", names(rd.Artboards))
	}

	// Refusals name the problem and change nothing.
	dWrite(t, es, id, DesignOp{Add: &DesignAdd{Name: "Trùng", HTML: ""}}, DesignOp{Add: &DesignAdd{Name: "Trùng", HTML: ""}})
	rd = dRead(t, es, DesignReadIn{ID: id})
	var dups []string
	for _, a := range rd.Artboards {
		if a.Name == "Trùng" {
			dups = append(dups, a.ID)
		}
	}
	many := make([]DesignOp, 51)
	for i := range many {
		many[i] = DesignOp{Delete: "Home"}
	}
	for _, bad := range []struct {
		ops  []DesignOp
		want []string
	}{
		{[]DesignOp{{Update: &DesignUpdate{Artboard: "Trùng", X: ptr(1.0)}}}, dups},
		{[]DesignOp{{Delete: "Không có"}}, []string{`"Không có"`}},
		{[]DesignOp{{Delete: "Home", Resolve: "x"}}, []string{"op 1"}},
		{[]DesignOp{{}}, []string{"op 1"}},
		{many, []string{"50"}},
		{[]DesignOp{{Add: &DesignAdd{Name: "X", Kind: "tv", HTML: ""}}}, []string{"kind"}},
		{[]DesignOp{{Order: []string{"Home", "Home"}}}, []string{"Home"}},
	} {
		msg := call(t, es, "design_write", DesignWriteIn{ID: id, Ops: bad.ops}, nil)
		for _, w := range bad.want {
			if msg == "" || !strings.Contains(msg, w) {
				t.Errorf("ops %+v: error %q, want %q", bad.ops[0], msg, w)
			}
		}
	}
	if after := dRead(t, es, DesignReadIn{ID: id}); after.Seq != rd.Seq {
		t.Fatalf("refused writes changed the design: seq %d -> %d", rd.Seq, after.Seq)
	}
	// if_seq refuses writing over newer changes.
	old := int64(1)
	if msg := call(t, es, "design_write", DesignWriteIn{ID: id, IfSeq: &old, Ops: []DesignOp{{Delete: "Home"}}}, nil); !strings.Contains(msg, "design_read") {
		t.Fatalf("stale if_seq = %q", msg)
	}
}

func TestDesignWriteNeedsSeq(t *testing.T) {
	e := newEnv(t)
	_, edKey, _, id := designPage(t, e)
	es := e.session(t, edKey)
	dRead(t, es, DesignReadIn{ID: id})
	if msg := call(t, es, "design_write", DesignWriteIn{ID: id, Ops: []DesignOp{{Update: &DesignUpdate{Artboard: "Màn hình 1", HTML: ptr("<p>x</p>")}}}}, nil); !strings.Contains(msg, "html_seq") {
		t.Fatalf("html without html_seq = %q", msg)
	}
	rd := dRead(t, es, DesignReadIn{ID: id, Artboard: "a1"})
	dWrite(t, es, id, DesignOp{Update: &DesignUpdate{Artboard: "a1", HTML: ptr("<p>x</p>"), HTMLSeq: &rd.HTMLSeq}})
	if rd = dRead(t, es, DesignReadIn{ID: id, Artboard: "Màn hình 1"}); rd.HTML != "<p>x</p>" {
		t.Fatalf("html = %q", rd.HTML)
	}
}

func TestDesignWriteStaleHTML(t *testing.T) {
	e := newEnv(t)
	oKey, edKey, _, id := designPage(t, e)
	es, ow := e.session(t, edKey), e.session(t, oKey)
	stale := dRead(t, es, DesignReadIn{ID: id, Artboard: "a1"}).HTMLSeq
	fresh := dRead(t, ow, DesignReadIn{ID: id, Artboard: "a1"}).HTMLSeq
	dWrite(t, ow, id, DesignOp{Update: &DesignUpdate{Artboard: "a1", HTML: ptr("<h1>Người sửa</h1>"), HTMLSeq: &fresh}})
	// A move does not touch the html record, so it does not make a read stale.
	dWrite(t, ow, id, DesignOp{Update: &DesignUpdate{Artboard: "a1", X: ptr(10.0)}})
	msg := call(t, es, "design_write", DesignWriteIn{ID: id, Ops: []DesignOp{{Update: &DesignUpdate{Artboard: "a1", HTML: ptr("<h1>Claude</h1>"), HTMLSeq: &stale}}}}, nil)
	if !strings.Contains(msg, "Artboard đã được sửa sau lần đọc — đọc lại rồi ghép thay đổi") {
		t.Fatalf("stale html_seq = %q", msg)
	}
	rd := dRead(t, es, DesignReadIn{ID: id, Artboard: "a1"})
	if rd.HTML != "<h1>Người sửa</h1>" {
		t.Fatalf("html = %q", rd.HTML)
	}
	dWrite(t, es, id, DesignOp{Update: &DesignUpdate{Artboard: "a1", HTML: ptr("<h1>Claude</h1>"), HTMLSeq: &rd.HTMLSeq}})
}

func TestDesignCommentOps(t *testing.T) {
	e := newEnv(t)
	oKey, edKey, _, id := designPage(t, e)
	es, ow := e.session(t, edKey), e.session(t, oKey)
	thread := dWrite(t, es, id, DesignOp{Comment: &DesignCommentIn{Artboard: "Màn hình 1", X: 0.25, Y: 0.5, Text: "Nút to hơn"}}).IDs[0]
	reply := dWrite(t, ow, id, DesignOp{Reply: &DesignReplyIn{Thread: thread, Text: "Đã sửa"}}, DesignOp{Resolve: thread}).IDs[0]
	rd := dRead(t, es, DesignReadIn{ID: id})
	if len(rd.Threads) != 1 {
		t.Fatalf("threads = %+v", rd.Threads)
	}
	th := rd.Threads[0]
	if th.ID != thread || th.Artboard != "a1" || th.X != 0.25 || th.Y != 0.5 || th.Text != "Nút to hơn" || th.By != "editor@example.com" || !th.Resolved || th.At == "" {
		t.Fatalf("thread = %+v", th)
	}
	if len(th.Replies) != 1 || th.Replies[0].ID != reply || th.Replies[0].By != "a@example.com" || th.Replies[0].Text != "Đã sửa" {
		t.Fatalf("replies = %+v", th.Replies)
	}
	dWrite(t, es, id, DesignOp{Reopen: thread})
	if rd = dRead(t, es, DesignReadIn{ID: id}); rd.Threads[0].Resolved {
		t.Fatalf("reopen: %+v", rd.Threads[0])
	}
	for _, bad := range []DesignOp{{Resolve: reply}, {Reply: &DesignReplyIn{Thread: reply, Text: "x"}}, {Reopen: "không-có"}} {
		if msg := call(t, es, "design_write", DesignWriteIn{ID: id, Ops: []DesignOp{bad}}, nil); msg == "" {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestDesignReadOutline(t *testing.T) {
	e := newEnv(t)
	_, edKey, _, id := designPage(t, e)
	es := e.session(t, edKey)
	html := `<style>h1{}</style><h1>Chào bạn</h1><p>x</p><button>Mua ngay</button>`
	dWrite(t, es, id, DesignOp{Add: &DesignAdd{Name: "Bán hàng", HTML: html}})
	rd := dRead(t, es, DesignReadIn{ID: id, Artboard: "Bán hàng"})
	a := byName(t, rd.Artboards, "Bán hàng")
	if !slices.Equal(a.Outline, []string{"h1: Chào bạn", "button: Mua ngay"}) || a.HTMLBytes != len(html) {
		t.Fatalf("artboard = %+v", a)
	}
	if rd.HTML != html || rd.HTMLSeq <= 1 {
		t.Fatalf("html %q seq %d", rd.HTML, rd.HTMLSeq)
	}
	if msg := call(t, es, "design_read", DesignReadIn{ID: id, Artboard: "Không có"}, nil); !strings.Contains(msg, "Không có") {
		t.Fatalf("unknown artboard read = %q", msg)
	}
}

func TestDesignViewerRefused(t *testing.T) {
	e := newEnv(t)
	_, _, vKey, id := designPage(t, e)
	vs := e.session(t, vKey)
	if rd := dRead(t, vs, DesignReadIn{ID: id, Artboard: "a1"}); len(rd.Artboards) != 1 {
		t.Fatalf("viewer read = %+v", rd)
	}
	if msg := call(t, vs, "design_write", DesignWriteIn{ID: id, Ops: []DesignOp{{Delete: "a1"}}}, nil); !strings.Contains(msg, "forbidden") {
		t.Fatalf("viewer design_write = %q", msg)
	}
	_, other := e.user(t, "other@example.com")
	if msg := call(t, e.session(t, other), "design_read", DesignReadIn{ID: id}, nil); msg == "" {
		t.Fatal("a non-member read the design")
	}
}

func TestDesignWriteVisibleInStream(t *testing.T) {
	e := newEnv(t)
	_, edKey, _, id := designPage(t, e)
	es := e.session(t, edKey)
	dRead(t, es, DesignReadIn{ID: id})
	c := live.NewClient(live.Author{ID: 99, Name: "x"}, true, false)
	defer e.hub.Subscribe(id, c)()
	dWrite(t, es, id, DesignOp{Add: &DesignAdd{Name: "Mới", HTML: "<h1>Xin chào</h1>"}})
	select {
	case ev := <-c.Events():
		if ev.Name != "batch" || !strings.Contains(string(ev.Data), "editor@example.com") || !strings.Contains(string(ev.Data), "Xin chào") {
			t.Fatalf("event %s %s", ev.Name, ev.Data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no batch event")
	}
}

func TestDesignToolsKnowTheKind(t *testing.T) {
	e := newEnv(t)
	oKey, _, _, designID := designPage(t, e)
	ow := e.session(t, oKey)
	if msg := call(t, ow, "sheet_read", SheetReadIn{ID: designID}, nil); !strings.Contains(msg, "design_read") {
		t.Errorf("sheet_read on a design = %q", msg)
	}
	var plain PublishOut
	mustCall(t, ow, "publish", PublishIn{Title: "P", Files: site("x")}, &plain)
	if msg := call(t, ow, "design_read", DesignReadIn{ID: plain.ID}, nil); !strings.Contains(msg, "_rt/design@1.js") {
		t.Errorf("design_read on a plain page = %q", msg)
	}
}

func TestPublishDescriptionMentionsDesign(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	res, err := e.session(t, key).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, tl := range res.Tools {
		var wants []string
		switch tl.Name {
		case "publish", "update":
			wants = []string{"design_write", "design-edit@1.js", "design-comments@1.js", "design-text@1.js", "design@1.js", "design@1.css", "live@1.js", "design.json", "data-goto", "#artboard:"}
		case "design_write":
			wants = []string{"html_seq", "data-goto", "#artboard:", "slide", "resolve"}
		case "design_read":
			wants = []string{"html_seq"}
		default:
			continue
		}
		seen++
		for _, w := range wants {
			if !strings.Contains(tl.Description, w) {
				t.Errorf("%s description lacks %q", tl.Name, w)
			}
		}
	}
	if seen != 4 {
		t.Fatalf("saw %d of the 4 tools", seen)
	}
}

func TestDesignReadFirstStartWins(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	seed := `{"artboards":[{"name":"A","start":1},{"name":"B","kind":"slide","start":1}]}`
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "D", Files: append(site(designShell), FileIn{Path: "design.json", Content: seed})}, &pub)
	rd := dRead(t, cs, DesignReadIn{ID: pub.ID})
	if !byName(t, rd.Artboards, "A").Start || byName(t, rd.Artboards, "B").Start || byName(t, rd.Artboards, "B").W != 1920 {
		t.Fatalf("artboards = %+v", rd.Artboards)
	}
}

// Tag-heavy HTML near the 700 KB cap must be stored unescaped, or it would blow the 1 MB record cap.
func TestDesignWriteTagHeavyHTML(t *testing.T) {
	e := newEnv(t)
	_, edKey, _, id := designPage(t, e)
	es := e.session(t, edKey)
	unit := "<p>Xin chào <b>bạn</b> & <i>Việt</i></p>"
	big := strings.Repeat(unit, (700<<10)/len(unit))
	out := dWrite(t, es, id, DesignOp{Add: &DesignAdd{Name: "Nặng", HTML: big}})
	rd := dRead(t, es, DesignReadIn{ID: id, Artboard: out.IDs[0]})
	if rd.HTML != big {
		t.Fatalf("html read back differs: %d bytes", len(rd.HTML))
	}
	dWrite(t, es, id, DesignOp{Update: &DesignUpdate{Artboard: out.IDs[0], HTML: ptr(big + "<p>Thêm</p>"), HTMLSeq: &rd.HTMLSeq}})
	_, recs, err := e.live.Snapshot(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Coll == "html" && r.ID == out.IDs[0] {
			escaped := strings.Contains(string(r.Data), `\u003c`)
			if !strings.Contains(string(r.Data), "<p>Thêm</p>") || escaped || len(r.Data) > 1<<20 {
				t.Fatalf("stored html record: %d bytes, escaped=%v", len(r.Data), escaped)
			}
			return
		}
	}
	t.Fatal("no html record")
}

func TestDesignComponents(t *testing.T) {
	e := newEnv(t)
	_, edKey, vKey, id := designPage(t, e)
	es := e.session(t, edKey)

	if rd := dRead(t, es, DesignReadIn{ID: id}); rd.Components == nil || len(rd.Components) != 0 {
		t.Fatalf("components on a new design = %#v", rd.Components)
	}
	out := dWrite(t, es, id, DesignOp{Component: &DesignComponentIn{Name: ptr("Nút"), HTML: ptr(`<button data-slot="label">Mua</button>`), CSS: ptr("button{color:red}")}})
	if len(out.IDs) != 1 || !live.ValidID(out.IDs[0]) {
		t.Fatalf("ids = %v", out.IDs)
	}
	cid := out.IDs[0]
	rd := dRead(t, e.session(t, vKey), DesignReadIn{ID: id})
	if len(rd.Components) != 1 || rd.Components[0] != (DesignComponentOut{ID: cid, Name: "Nút", HTML: `<button data-slot="label">Mua</button>`, CSS: "button{color:red}"}) {
		t.Fatalf("components = %+v", rd.Components)
	}

	dWrite(t, es, id, DesignOp{Component: &DesignComponentIn{ID: cid, HTML: ptr(`<a data-slot="label">Mua ngay</a>`)}})
	if c := dRead(t, es, DesignReadIn{ID: id}).Components[0]; c.Name != "Nút" || c.HTML != `<a data-slot="label">Mua ngay</a>` || c.CSS != "button{color:red}" {
		t.Fatalf("after update = %+v", c)
	}

	for _, bad := range []struct {
		op   DesignOp
		want string
	}{
		{DesignOp{Component: &DesignComponentIn{ID: "nope", Name: ptr("X")}}, `"nope"`},
		{DesignOp{Component: &DesignComponentIn{HTML: ptr("<p></p>")}}, "name"},
		{DesignOp{Component: &DesignComponentIn{Name: ptr(""), HTML: ptr("<p></p>")}}, "tên component"},
		{DesignOp{DeleteComponent: "nope"}, `"nope"`},
	} {
		if msg := call(t, es, "design_write", DesignWriteIn{ID: id, Ops: []DesignOp{bad.op}}, nil); !strings.Contains(msg, bad.want) {
			t.Errorf("%+v: error %q, want %q", bad.op, msg, bad.want)
		}
	}

	dWrite(t, es, id, DesignOp{DeleteComponent: cid})
	if rd := dRead(t, es, DesignReadIn{ID: id}); len(rd.Components) != 0 {
		t.Fatalf("after delete = %+v", rd.Components)
	}
}
