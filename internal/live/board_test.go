package live

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func TestBoardValidator(t *testing.T) {
	nums := func(n int) string { return "[" + strings.TrimSuffix(strings.Repeat("1,", n), ",") + "]" }
	img := func(src string) string { return `{"type":"image","x":0,"y":0,"src":"` + src + `"}` }
	tests := []struct {
		coll, id, data string
		ok             bool
	}{
		{"elements", "e1", `{"type":"shape","kind":"rect","x":1,"y":2,"w":3,"h":4}`, true},
		{"elements", "e1", `{"type":"shape","x":1,"y":2,"extra":{"kept":true}}`, true},
		{"elements", "e1", `{"x":1,"y":2}`, false},
		{"elements", "e1", `{"type":5,"x":1,"y":2}`, false},
		{"elements", "e1", `{"type":"text","x":"1","y":2}`, false},
		{"elements", "e1", `{"type":"text","x":1}`, false},
		{"elements", "e1", `{"type":"container","x":null,"y":2}`, false},
		{"elements", "e1", `{"type":"arrow","from":"a","to":[1,2]}`, true},
		{"elements", "e1", `{"type":"sticker"}`, true},
		{"elements", "e1", `{"type":"stroke","x":0,"y":0,"points":[0,0,1,1]}`, true},
		{"elements", "e1", `{"type":"stroke","x":0,"y":0,"points":[0,0,1]}`, false},
		{"elements", "e1", `{"type":"stroke","x":0,"y":0,"points":[0,"a"]}`, false},
		{"elements", "e1", `{"type":"stroke","x":0,"y":0}`, false},
		{"elements", "e1", `{"type":"stroke","x":0,"y":0,"points":` + nums(8000) + `}`, true},
		{"elements", "e1", `{"type":"stroke","x":0,"y":0,"points":` + nums(8002) + `}`, false},
		{"elements", "e1", `{"type":"line","x":0,"y":0,"points":[0,0,40,30],"headEnd":"arrow"}`, true},
		{"elements", "e1", `{"type":"line","x":0,"y":0,"points":[0,0,40]}`, false},
		{"elements", "e1", `{"type":"line","x":0,"y":0,"points":[0,"a"]}`, false},
		{"elements", "e1", `{"type":"line","x":0,"y":0}`, false},
		{"elements", "e1", `{"type":"line","points":[0,0,1,1]}`, false},
		{"elements", "e1", `{"type":"line","x":0,"y":0,"points":` + nums(8002) + `}`, false},
		{"elements", "e1", img("data:image/png;base64,AAAA"), true},
		{"elements", "e1", img("data:image/svg+xml,%3Csvg%3E"), true},
		{"elements", "e1", img("data:image/webp;base64,AA"), true},
		{"elements", "e1", img("data:image/gif;base64,AA"), false},
		{"elements", "e1", img("data:image/pngx;base64,AA"), false},
		{"elements", "e1", img("https://img.example.com/a.png"), false},
		{"elements", "e1", img("data:image/png;base64," + strings.Repeat("A", 200<<10)), false},
		{"elements", "e1", `{"type":"table","x":0,"y":0,"cols":{},"rows":{}}`, true},
		{"meta", "board", `{"v":1,"title":"T","order":["e1","e2"]}`, true},
		{"meta", "board", `{"v":1}`, true},
		{"meta", "other", `{"v":1}`, false},
		{"meta", "board", `{"order":"e1"}`, false},
		{"meta", "board", `{"order":["e1",2]}`, false},
		{"meta", "board", `{"order":["bad id!"]}`, false},
		{"meta", "board", `{"order":[".."]}`, false},
		{"meta", "board", `{"present":["s1","f2"]}`, true},
		{"meta", "board", `{"present":"s1"}`, false},
		{"meta", "board", `{"present":["bad id!"]}`, false},
	}
	for i, tc := range tests {
		var m map[string]json.RawMessage
		must(t, json.Unmarshal([]byte(tc.data), &m))
		err := BoardValidator(tc.coll, tc.id, m)
		if (err == nil) != tc.ok {
			t.Errorf("%d %s/%s %.80s: err = %v, want ok %v", i, tc.coll, tc.id, tc.data, err, tc.ok)
		}
	}
}

const boardJSON = `{"meta":{"v":1,"title":"Seed","order":["e1","e2"]},
	"elements":{"e1":{"type":"text","x":0,"y":0,"text":"Hello"},"e2":{"type":"shape","kind":"rect","x":10,"y":10,"w":50,"h":50}}}`

func newSeedEnv(t *testing.T, files ...pages.File) *httpEnv {
	t.Helper()
	e := newHTTPEnv(t)
	e.srv.Register(Board)
	if len(files) > 0 {
		var err error
		e.page, err = e.ps.NewVersion(context.Background(), e.owner, e.page.ID, 1,
			append([]pages.File{{Path: "index.html", Data: []byte(boardShell)}}, files...), nil)
		must(t, err)
	}
	return e
}

// versionTok is a member content token for the page's current version.
func (e *httpEnv) versionTok(uid int64) string {
	return content.Sign(e.key, content.Token{PageID: e.page.ID, Version: e.page.CurrentVersion,
		Exp: e.clock.now().Add(15 * time.Minute), UserID: uid})
}

func TestSeedOnceFromBoardJSON(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t, pages.File{Path: "board.json", Data: []byte(boardJSON)})

	// First open by a viewer seeds, attributed to the owner.
	_, h := e.stream(t, e.versionTok(e.viewer.ID), 0)
	if h.Seq != 1 || h.Snapshot == nil || len(*h.Snapshot) != 3 {
		t.Fatalf("first hello = %+v", h)
	}
	seq, meta, els, _, err := e.srv.Read(ctx, e.editor.ID, e.page.ID)
	must(t, err)
	if seq != 1 || !strings.Contains(string(meta), `"Seed"`) || len(els) != 2 {
		t.Fatalf("read = %d %s %v", seq, meta, els)
	}

	// Second open does not re-seed.
	_, h = e.stream(t, e.versionTok(e.editor.ID), 0)
	if h.Seq != 1 {
		t.Fatalf("second hello seq = %d", h.Seq)
	}

	// An edited board is not overwritten, even once every element is deleted.
	_, err = e.srv.Write(ctx, e.editor.ID, e.page.ID, []Op{{Op: "delete", Coll: "elements", ID: "e1"}, {Op: "delete", Coll: "elements", ID: "e2"}})
	must(t, err)
	_, h = e.stream(t, e.versionTok(e.owner.ID), 0)
	seq, _, els, _, err = e.srv.Read(ctx, e.owner.ID, e.page.ID)
	must(t, err)
	if h.Seq != 2 || seq != 2 || len(els) != 0 {
		t.Fatalf("after delete: hello %d, read %d, %d elements", h.Seq, seq, len(els))
	}
}

func TestSeedLargeBoardAndBadFile(t *testing.T) {
	ctx := context.Background()
	var b strings.Builder
	b.WriteString(`{"elements":{`)
	for i := range 150 {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `"e%d":{"type":"text","x":%d,"y":0,"text":"t"}`, i, i)
	}
	b.WriteString(`}}`)
	e := newSeedEnv(t, pages.File{Path: "board.json", Data: []byte(b.String())})
	_, _, els, _, err := e.srv.Read(ctx, e.viewer.ID, e.page.ID)
	must(t, err)
	if len(els) != 150 {
		t.Fatalf("seeded %d elements, want 150 in one batch", len(els))
	}

	// A broken board.json never blocks opening the board.
	e2 := newSeedEnv(t, pages.File{Path: "board.json", Data: []byte(`{"elements":{"e1":{"x":1}}}`)})
	seq, _, els, _, err := e2.srv.Read(ctx, e2.viewer.ID, e2.page.ID)
	if err != nil || seq != 0 || len(els) != 0 {
		t.Fatalf("bad seed read = %d %v %v", seq, els, err)
	}
	_, h := e2.stream(t, e2.versionTok(e2.viewer.ID), 0)
	if h.Seq != 0 {
		t.Fatalf("bad seed hello = %+v", h)
	}
}

func TestBoardWriteRoles(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t)
	op := []Op{{Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0}`)}}
	if _, err := e.srv.Write(ctx, e.viewer.ID, e.page.ID, op); err != pages.ErrForbidden {
		t.Fatalf("viewer write err = %v", err)
	}
	stranger := e.user(t, "stranger@example.com")
	if _, err := e.srv.Write(ctx, stranger.ID, e.page.ID, op); err != pages.ErrNotFound {
		t.Fatalf("stranger write err = %v", err)
	}
	seq, err := e.srv.Write(ctx, e.editor.ID, e.page.ID, op)
	if err != nil || seq != 1 {
		t.Fatalf("editor write = %d %v", seq, err)
	}
	c := NewClient(Author{ID: e.editor.ID, Name: "editor"}, true, false)
	e.hub.Subscribe(e.page.ID, c)
	_, _, _, online, err := e.srv.Read(ctx, e.viewer.ID, e.page.ID)
	if err != nil || len(online) != 1 || online[0].Name != "editor" {
		t.Fatalf("online = %v %v", online, err)
	}
}

func TestSeedUsesCurrentVersion(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t, pages.File{Path: "board.json", Data: []byte(`{"elements":{"stale":{"type":"text","x":0,"y":0}}}`)})
	oldTok := e.versionTok(e.viewer.ID)
	var err error
	e.page, err = e.ps.NewVersion(ctx, e.owner, e.page.ID, e.page.CurrentVersion, []pages.File{
		{Path: "index.html", Data: []byte(boardShell)},
		{Path: "board.json", Data: []byte(`{"elements":{"fresh":{"type":"text","x":0,"y":0}}}`)},
	}, nil)
	must(t, err)

	// A stream opened on an older version still seeds from the current one.
	_, h := e.stream(t, oldTok, 0)
	if h.Snapshot == nil || len(*h.Snapshot) != 1 || (*h.Snapshot)[0].ID != "fresh" {
		t.Fatalf("hello = %+v", h)
	}
}

func TestRefusedSeedNotRetried(t *testing.T) {
	ctx := context.Background()
	e := newSeedEnv(t, pages.File{Path: "board.json", Data: []byte(`{"elements":{"e1":{"x":1}}}`)})
	_, err := e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	pubTok := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: e.page.CurrentVersion, Exp: e.clock.now().Add(time.Minute), Public: true, LinkGen: e.linkGen()})
	e.stream(t, pubTok, 0)
	e.stream(t, pubTok, 0)
	e.stream(t, e.versionTok(e.viewer.ID), 0)
	if _, _, _, _, err := e.srv.Read(ctx, e.viewer.ID, e.page.ID); err != nil {
		t.Fatal(err)
	}
	if e.srv.seedApplies != 1 {
		t.Fatalf("seed applied %d times, want 1", e.srv.seedApplies)
	}

	// A new version gets its own try.
	e.page, err = e.ps.NewVersion(ctx, e.owner, e.page.ID, e.page.CurrentVersion, []pages.File{
		{Path: "index.html", Data: []byte(boardShell)},
		{Path: "board.json", Data: []byte(boardJSON)},
	}, nil)
	must(t, err)
	_, h := e.stream(t, e.versionTok(e.viewer.ID), 0)
	if h.Seq != 1 || e.srv.seedApplies != 2 {
		t.Fatalf("after new version: hello seq %d, applies %d", h.Seq, e.srv.seedApplies)
	}
}
