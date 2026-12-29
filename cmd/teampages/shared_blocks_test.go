package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

const (
	sourceText  = "NGUONBIMAT"
	sourceTitle = "Tieu de nguon"
	noPage      = "0a1b2c3d-0000-4000-8000-00000000000a"
)

type sharedEnv struct {
	claimEnv
	ctx                                context.Context
	owner, reader, outsider            auth.User
	ownerSess, readerSess, outsideSess string
	src, host                          pages.Page
}

func newSharedEnv(t *testing.T) sharedEnv {
	t.Helper()
	e := sharedEnv{claimEnv: newClaimEnv(t), ctx: context.Background()}
	e.owner, e.ownerSess = e.user(t, "owner@example.com")
	e.reader, e.readerSess = e.user(t, "reader@example.com")
	e.outsider, e.outsideSess = e.user(t, "outsider@example.com")
	e.src = e.doc(t, sourceTitle, "# Mo dau\n\ntruoc\n\n## Gia\n\n"+sourceText+"\n\n### Chi tiet\n\ncon\n\n## Het\n\nsau")
	e.host = e.doc(t, "Trang chua", "mo")
	e.share(t, e.owner, e.src.ID, e.reader, pages.RoleView)
	e.share(t, e.owner, e.host.ID, e.reader, pages.RoleEdit)
	e.share(t, e.owner, e.host.ID, e.outsider, pages.RoleEdit)
	return e
}

func (e sharedEnv) doc(t *testing.T, title, md string) pages.Page {
	t.Helper()
	seed, _ := json.Marshal(map[string]string{"markdown": md})
	p := e.page(t, e.owner, title, templates.Shell(doc.Kind.Name, title, seed)...)
	if _, err := e.a.liveSrv.View(context.Background(), e.owner.ID, p.ID, doc.Kind.Name); err != nil {
		t.Fatal(err)
	}
	return p
}

func sharedOp(id, at, page, block string) live.Op {
	return live.Op{Op: "set", Coll: "blocks", ID: id, Data: json.RawMessage(fmt.Sprintf(`{"at":%q,"type":"embed","page":%q,"block":%q}`, at, page, block))}
}

func (e sharedEnv) write(t *testing.T, u auth.User, page string, ops ...live.Op) error {
	t.Helper()
	_, err := e.a.liveSrv.Update(e.ctx, u.ID, page, doc.Kind.Name, len(ops), func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
	return err
}

func (e sharedEnv) must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func (e sharedEnv) computed(t *testing.T, tok string) (int, string) {
	t.Helper()
	return e.call(t, contentHost, "GET", "/t/"+tok+"/_live/computed", "", "")
}

func (e sharedEnv) resolve(t *testing.T, sess, page string) (string, doc.SharedOut) {
	t.Helper()
	status, body := e.computed(t, e.frameToken(t, sess, page))
	var out doc.SharedOut
	if status != http.StatusOK || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("computed = %d %s", status, body)
	}
	return body, out
}

func (e sharedEnv) embed(t *testing.T) string {
	t.Helper()
	e.must(t, e.write(t, e.owner, e.host.ID, sharedOp("x1", "a5", e.src.ID, "b3")))
	return e.src.ID + "#b3"
}

func texts(s doc.SharedBlock) string {
	var out []string
	for _, b := range s.Blocks {
		out = append(out, b.Type+":"+doc.PlainText(b.Runs))
	}
	return strings.Join(out, "|")
}

func TestSharedBlockShowsTheSectionToReadersOfTheSource(t *testing.T) {
	e := newSharedEnv(t)
	ref := e.embed(t)
	e.must(t, e.write(t, e.owner, e.host.ID, sharedOp("x2", "a6", e.src.ID, "b2"), sharedOp("x3", "a7", e.src.ID, "gone")))
	_, out := e.resolve(t, e.readerSess, e.host.ID)
	got := out.Shared[ref]
	if want := "heading:Gia|paragraph:" + sourceText + "|heading:Chi tiet|paragraph:con"; got.State != "ok" || texts(got) != want {
		t.Errorf("section = %+v", got)
	}
	if got.Title != sourceTitle || got.URL != "http://"+appHost+"/a/"+e.src.ID+"#block=b3" {
		t.Errorf("source = %q %q", got.Title, got.URL)
	}
	if one := out.Shared[e.src.ID+"#b2"]; texts(one) != "paragraph:truoc" {
		t.Errorf("one block = %+v", one)
	}
	if gone := out.Shared[e.src.ID+"#gone"]; gone.State != "deleted" || gone.Title != sourceTitle || len(gone.Blocks) != 0 {
		t.Errorf("deleted block = %+v", gone)
	}
}

func TestSharedBlockTellsAnOutsiderNothing(t *testing.T) {
	e := newSharedEnv(t)
	trashed := e.doc(t, sourceTitle, sourceText)
	bodies := map[string]string{}
	for name, ref := range map[string][2]string{"no access": {e.src.ID, "b3"}, "deleted block": {e.src.ID, "gone"}, "trashed": {trashed.ID, "b1"}} {
		h := e.doc(t, "Trang", "x")
		e.share(t, e.owner, h.ID, e.outsider, pages.RoleView)
		e.must(t, e.write(t, e.owner, h.ID, sharedOp("x1", "a5", ref[0], ref[1])))
		bodies[name] = h.ID
	}
	e.must(t, e.a.pages.Delete(e.ctx, e.owner, trashed.ID))
	missing := e.doc(t, "Trang", "x")
	e.share(t, e.owner, missing.ID, e.outsider, pages.RoleView)
	if _, err := e.a.liveSrv.EditAsSystem(e.ctx, missing.ID, doc.Kind.Name, 1, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{sharedOp("x1", "a5", noPage, "b1")}, nil
	}); err != nil {
		t.Fatal(err)
	}
	bodies["does not exist"] = missing.ID
	want, _ := e.resolve(t, e.outsideSess, missing.ID)
	for name, id := range bodies {
		if body, out := e.resolve(t, e.outsideSess, id); body != want || len(out.Shared) != 0 {
			t.Errorf("%s answers %s, a page that does not exist %s", name, body, want)
		}
	}
	if _, out := e.resolve(t, e.ownerSess, bodies["trashed"]); len(out.Shared) != 0 {
		t.Errorf("a source in the trash shows %+v", out.Shared)
	}
}

func TestSharedBlockNeverReachesPublicOrRenderedCopies(t *testing.T) {
	e := newSharedEnv(t)
	e.embed(t)
	for _, id := range []string{e.src.ID, e.host.ID} {
		if _, err := e.a.pages.EnablePublicLink(e.ctx, e.owner, id); err != nil {
			t.Fatal(err)
		}
	}
	e.must(t, e.a.pages.SetRefs(e.ctx, e.host.ID, []string{e.src.ID}))
	o, err := e.a.pages.PublicLinkOptions(e.ctx, e.owner, e.host.ID)
	e.must(t, err)
	_, body := e.call(t, appHost, "GET", "/p/"+o.Token+"/frame-url?own=1", "", "")
	var out struct{ URL string }
	e.must(t, json.Unmarshal([]byte(body), &out))
	_, render, err := signFrame(e.ctx, e.cfg, e.a.pages, e.host.ID, e.owner.ID)
	e.must(t, err)
	for name, u := range map[string]string{"public link and site": out.URL, "thumbnail and export": render} {
		tok := tokenIn(t, u)
		for _, route := range []string{"computed", "embeds"} {
			status, body := e.call(t, contentHost, "GET", "/t/"+tok+"/_live/"+route, "", "")
			if status != http.StatusOK || strings.Contains(body, sourceText) || strings.Contains(body, sourceTitle) || strings.Contains(body, e.src.ID) {
				t.Errorf("%s %s: %d %s", name, route, status, body)
			}
		}
		_, h := e.hello(t, tok, "stream")
		if b, _ := json.Marshal(h); strings.Contains(string(b), sourceText) || strings.Contains(string(b), sourceTitle) || strings.Contains(string(b), e.src.ID) || !strings.Contains(string(b), `"block":""`) {
			t.Errorf("%s stream: %s", name, b)
		}
		if status, _ := e.call(t, contentHost, "GET", "/t/"+tok+"/_live/refs?page="+e.src.ID, "", ""); status != http.StatusForbidden {
			t.Errorf("%s reads the source for the picker: %d", name, status)
		}
	}
	e.must(t, e.write(t, e.owner, e.host.ID, live.Op{Op: "set", Coll: "blocks", ID: "x9", Data: json.RawMessage(`{"at":"a9","type":"embed","page":"` + e.src.ID + `"}`)}))
	if _, body := e.call(t, contentHost, "GET", "/t/"+tokenIn(t, out.URL)+"/_live/embeds", "", ""); !strings.Contains(body, sourceTitle) {
		t.Errorf("an ordinary embed of a public page lost its title: %s", body)
	}
}

func TestSharedBlockIsNotStoredWithTheHost(t *testing.T) {
	e := newSharedEnv(t)
	e.embed(t)
	leak := func(where, s string) {
		t.Helper()
		if strings.Contains(s, sourceText) || strings.Contains(s, sourceTitle) {
			t.Errorf("%s holds the source: %s", where, s)
		}
	}
	e.resolve(t, e.ownerSess, e.host.ID)
	leak("records, history, drafts and archives", e.records(t, e.host.ID))
	render := searchRender(e.a.pages, e.a.live, e.a.liveSrv.Kind)
	_, text, _, err := render(e.ctx, e.host.ID)
	e.must(t, err)
	leak("search and AI index", text)
	site, err := siteText(e.a.pages, e.a.live, e.a.liveSrv.Kind)(e.ctx, pages.SiteEntry{PageID: e.host.ID, LiveKind: doc.Kind.Name, Version: 1})
	e.must(t, err)
	leak("site search", site)

	_, made := e.call(t, appHost, "POST", "/api/v1/keys", e.ownerSess, `{"name":"k"}`)
	var key struct{ Key string }
	e.must(t, json.Unmarshal([]byte(made), &key))
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(e.ctx,
		&mcp.StreamableClientTransport{Endpoint: e.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: keyTransport(key.Key)}}, nil)
	e.must(t, err)
	defer cs.Close()
	res, err := cs.CallTool(e.ctx, &mcp.CallToolParams{Name: "doc_read", Arguments: map[string]any{"id": e.host.ID}})
	e.must(t, err)
	b, _ := json.Marshal(res.StructuredContent)
	leak("MCP doc_read", string(b))
	if s := string(b); !strings.Contains(s, `"page":"`+e.src.ID+`"`) || !strings.Contains(s, `"source_block":"b3"`) || !strings.Contains(s, "/a/"+e.src.ID+"#block=b3") {
		t.Errorf("doc_read does not say where the block comes from: %s", s)
	}
	if res, err = cs.CallTool(e.ctx, &mcp.CallToolParams{Name: "doc_write", Arguments: map[string]any{"id": e.host.ID, "ops": []any{map[string]any{"move": map[string]any{"id": "x1", "first": true}}}}}); err != nil || res.IsError {
		t.Fatalf("move = %+v %v", res, err)
	}
	if !strings.Contains(e.records(t, e.host.ID), `\"block\":\"b3\"`) && !strings.Contains(e.records(t, e.host.ID), `"block":"b3"`) {
		t.Errorf("a move over MCP dropped the source block: %s", e.records(t, e.host.ID))
	}
}

func TestSharedBlockIsReadOnlyByTheAppsOwnPage(t *testing.T) {
	e := newSharedEnv(t)
	trap := e.page(t, e.owner, "Bay", scripted(templates.Shell(doc.Kind.Name, "Bay", nil))...)
	e.share(t, e.owner, trap.ID, e.reader, pages.RoleView)
	if err := e.write(t, e.owner, trap.ID, sharedOp("x1", "a5", e.src.ID, "b3")); err != nil {
		t.Fatal(err)
	}
	for name, tok := range e.tokens(t, e.readerSess, trap.ID) {
		for _, route := range []string{"computed", "refs?page=" + e.src.ID} {
			if status, body := e.call(t, contentHost, "GET", "/t/"+tok+"/_live/"+route, "", ""); status != http.StatusForbidden {
				t.Errorf("a page with its author's script reads %s with a %s token: %d %s", route, name, status, body)
			}
		}
	}
	e.embed(t)
	snap := content.Sign(e.key, content.Token{PageID: e.host.ID, Version: 1, Exp: time.Now().Add(time.Minute), UserID: e.reader.ID, Snapshot: 1})
	if status, body := e.computed(t, snap); status != http.StatusForbidden {
		t.Errorf("history preview = %d %s", status, body)
	}
}

func TestSharedBlockHidesPendingSuggestionsAndDrafts(t *testing.T) {
	e := newSharedEnv(t)
	ref := e.embed(t)
	e.must(t, e.write(t, e.owner, e.src.ID, live.Op{Op: "patch", Coll: "blocks", ID: "b4", Fields: map[string]json.RawMessage{
		"runs": json.RawMessage(`[{"t":"` + sourceText + `"},{"t":"DEXUAT","s":"s1","k":"+"}]`)}}))
	if _, err := e.a.liveSrv.DraftStart(e.ctx, e.owner.ID, e.src.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.liveSrv.DraftWrite(e.ctx, e.owner.ID, e.src.ID, []live.Op{{Op: "patch", Coll: "blocks", ID: "b4", Fields: map[string]json.RawMessage{"runs": json.RawMessage(`[{"t":"BANNHAP"}]`)}}}); err != nil {
		t.Fatal(err)
	}
	body, out := e.resolve(t, e.ownerSess, e.host.ID)
	if strings.Contains(body, "DEXUAT") || strings.Contains(body, "BANNHAP") || !strings.Contains(texts(out.Shared[ref]), sourceText) {
		t.Errorf("shared block shows %s", body)
	}
}

func TestSharedBlockIsBounded(t *testing.T) {
	e := newSharedEnv(t)
	big := strings.Repeat("x", 15000)
	md := "# Dai"
	for range 60 {
		md += "\n\n" + big
	}
	long := e.doc(t, "Dai", md)
	e.must(t, e.write(t, e.owner, e.src.ID, live.Op{Op: "set", Coll: "blocks", ID: "n1", Data: json.RawMessage(`{"at":"a35","type":"embed","page":"` + e.host.ID + `","block":"x1"}`)},
		live.Op{Op: "set", Coll: "blocks", ID: "n2", Data: json.RawMessage(`{"at":"a36","type":"toc"}`)}))
	ops := []live.Op{sharedOp("x1", "a5", e.src.ID, "b3"), sharedOp("x2", "a51", e.src.ID, "b3"), sharedOp("x3", "a52", long.ID, "b1")}
	for i := range doc.MaxShared {
		ops = append(ops, sharedOp(fmt.Sprint("y", i), fmt.Sprintf("b%02d1", i), e.src.ID, fmt.Sprint("z", i)))
	}
	e.must(t, e.write(t, e.owner, e.host.ID, ops...))
	body, out := e.resolve(t, e.ownerSess, e.host.ID)
	if strings.Contains(body, `"toc"`) {
		t.Error("a table of contents is shared")
	}
	nested := 0
	for _, b := range out.Shared[e.src.ID+"#b3"].Blocks {
		if b.Type == "embed" {
			nested++
			if b.Page != e.host.ID || len(b.Runs) != 0 {
				t.Errorf("nested block = %+v", b)
			}
		}
	}
	if nested != 1 {
		t.Errorf("%d nested blocks, want 1", nested)
	}
	cut := out.Shared[long.ID+"#b1"]
	if size := len(texts(cut)); !cut.Cut || size > doc.MaxSharedBytes || len(cut.Blocks) < 2 {
		t.Errorf("a long section: cut=%v, %d blocks, %d bytes", cut.Cut, len(cut.Blocks), size)
	}
	limited := 0
	for _, s := range out.Shared {
		if s.State == "limit" {
			limited++
		}
	}
	if len(out.Shared) != doc.MaxShared+2 || limited != 2 || out.Max != doc.MaxShared {
		t.Errorf("%d blocks, %d past the limit of %d", len(out.Shared), limited, out.Max)
	}
}

func TestSharingABlockNeedsAccessToItsSource(t *testing.T) {
	e := newSharedEnv(t)
	refused := func(err error) string {
		t.Helper()
		var r *live.RefusedError
		if !errors.As(err, &r) {
			t.Fatalf("not refused: %v", err)
		}
		return r.Reason
	}
	hidden, missing := refused(e.write(t, e.outsider, e.host.ID, sharedOp("x1", "a5", e.src.ID, "b3"))), refused(e.write(t, e.outsider, e.host.ID, sharedOp("x1", "a5", noPage, "b3")))
	if hidden != missing {
		t.Errorf("the refusal tells the two apart: %q %q", hidden, missing)
	}
	plain := live.Op{Op: "set", Coll: "blocks", ID: "x2", Data: json.RawMessage(`{"at":"a5","type":"embed","page":"` + e.src.ID + `"}`)}
	e.must(t, e.write(t, e.outsider, e.host.ID, plain))
	refused(e.write(t, e.outsider, e.host.ID, live.Op{Op: "patch", Coll: "blocks", ID: "x2", Fields: map[string]json.RawMessage{"block": json.RawMessage(`"b3"`)}}))
	refused(e.write(t, e.outsider, e.host.ID, live.Op{Op: "split", Coll: "blocks", ID: "b1", To: "x3", Data: sharedOp("x3", "a6", e.src.ID, "b3").Data, Base: map[string]json.RawMessage{"runs": json.RawMessage(`[{"t":"mo"}]`)}}))
	if _, err := e.a.liveSrv.DraftStart(e.ctx, e.outsider.ID, e.host.ID); err != nil {
		t.Fatal(err)
	}
	_, err := e.a.liveSrv.DraftWrite(e.ctx, e.outsider.ID, e.host.ID, []live.Op{sharedOp("x4", "a7", e.src.ID, "b3")})
	refused(err)
	e.must(t, e.write(t, e.reader, e.host.ID, sharedOp("x1", "a8", e.src.ID, "b3")))
	e.must(t, e.write(t, e.outsider, e.host.ID, live.Op{Op: "patch", Coll: "blocks", ID: "x1", Fields: map[string]json.RawMessage{"at": json.RawMessage(`"a4"`)}}))
	e.must(t, e.write(t, e.outsider, e.host.ID, sharedOp("x1", "a9", e.src.ID, "b3")))
	if _, err := e.a.pages.Access(e.ctx, e.outsider.ID, e.src.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("sharing a block gave access to its source: %v", err)
	}
	if _, out := e.resolve(t, e.outsideSess, e.host.ID); len(out.Shared) != 0 {
		t.Errorf("the outsider reads %+v", out.Shared)
	}
}

func TestSharedBlockFollowsEditsAndLostAccess(t *testing.T) {
	e := newSharedEnv(t)
	ref := e.embed(t)
	streams := map[string]*live.Client{}
	for name, u := range map[string]auth.User{"reader": e.reader, "outsider": e.outsider} {
		c := live.NewClient(live.Author{ID: u.ID}, true, false)
		defer e.a.hub.Subscribe(e.host.ID, c)()
		streams[name] = c
	}
	signalled := func(name string, wait time.Duration) bool {
		select {
		case ev := <-streams[name].Events():
			return ev.Name == "computed"
		case <-time.After(wait):
			return false
		}
	}
	e.resolve(t, e.readerSess, e.host.ID)
	e.resolve(t, e.outsideSess, e.host.ID)
	e.must(t, e.write(t, e.owner, e.src.ID, live.Op{Op: "patch", Coll: "blocks", ID: "b4", Fields: map[string]json.RawMessage{"runs": json.RawMessage(`[{"t":"moi"}]`)}}))
	if !signalled("reader", dashboard.RefreshEvery+3*time.Second) {
		t.Fatal("no signal after the source changed")
	}
	if _, out := e.resolve(t, e.readerSess, e.host.ID); !strings.Contains(texts(out.Shared[ref]), "moi") {
		t.Errorf("after the edit: %+v", out.Shared[ref])
	}
	e.must(t, e.a.pages.RemoveShare(e.ctx, e.owner, e.src.ID, e.reader.Email))
	if !signalled("reader", dashboard.RefreshEvery+3*time.Second) {
		t.Fatal("no signal after the reader lost access")
	}
	for range 2 {
		e.must(t, e.write(t, e.owner, e.src.ID, live.Op{Op: "patch", Coll: "blocks", ID: "b4", Fields: map[string]json.RawMessage{"runs": json.RawMessage(`[{"t":"sau"}]`)}}))
		if signalled("reader", dashboard.RefreshEvery+500*time.Millisecond) {
			t.Error("someone who lost access and did not ask again learns that the source changed")
		}
	}
	if _, out := e.resolve(t, e.readerSess, e.host.ID); len(out.Shared) != 0 {
		t.Errorf("after losing access: %+v", out.Shared)
	}
	if signalled("outsider", 50*time.Millisecond) {
		t.Error("someone without access learns that the source changed")
	}
}

func TestOfflineCopyLeavesSharedBlocksOut(t *testing.T) {
	e := newSharedEnv(t)
	e.embed(t)
	owner := signIn(t, e.a.handler, e.a.store, e.key, e.owner.Email)
	owner.do("GET", "/a/"+e.host.ID, nil, "")
	w := owner.do("GET", "/offline/a/"+e.host.ID, nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Nội dung nhúng") {
		t.Fatalf("copy = %d %s", w.Code, w.Body)
	}
	if s := w.Body.String(); strings.Contains(s, sourceText) || strings.Contains(s, sourceTitle) || strings.Contains(s, e.src.ID) {
		t.Errorf("the offline copy holds the source: %s", s)
	}
}

func TestPublicStreamNeverNamesTheSourceOfASharedBlock(t *testing.T) {
	e := newSharedEnv(t)
	pub := live.NewClient(live.Author{}, false, true)
	defer e.a.hub.Subscribe(e.host.ID, pub)()
	e.embed(t)
	select {
	case ev := <-pub.Events():
		if s := string(ev.Public); strings.Contains(s, e.src.ID) || strings.Contains(s, "b3") || !strings.Contains(s, "embed") {
			t.Errorf("public batch: %s", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no batch")
	}
}

func TestATemplateKeepsItsSharedBlocks(t *testing.T) {
	e := newSharedEnv(t)
	e.embed(t)
	_, recs, err := e.a.liveSrv.TemplateRecords(e.ctx, e.owner.ID, e.host.ID)
	e.must(t, err)
	made := e.doc(t, "Tu mau", "x")
	if _, err := e.a.liveSrv.Fill(e.ctx, e.owner.ID, made.ID, recs); err != nil {
		t.Fatal(err)
	}
	if _, out := e.resolve(t, e.ownerSess, made.ID); len(out.Shared) != 1 {
		t.Errorf("a page made from a template shows %+v", out.Shared)
	}
}

func TestSharedBlocksAreLimitedPerPersonAcrossPages(t *testing.T) {
	e := newSharedEnv(t)
	e.embed(t)
	other := e.doc(t, "Khac", "x")
	e.must(t, e.write(t, e.owner, other.ID, sharedOp("x1", "a5", e.src.ID, "b3")))
	s := doc.NewShared(e.a.liveSrv, "", func(string, int64, []string) {})
	for i := range doc.MaxSharedReads {
		if _, err := s.Compute(e.ctx, []string{e.host.ID, other.ID}[i%2], e.owner.ID, false); err != nil {
			t.Fatalf("read %d: %v", i+1, err)
		}
	}
	if _, err := s.Compute(e.ctx, other.ID, e.owner.ID, false); !errors.Is(err, live.ErrRate) {
		t.Errorf("past the limit: %v", err)
	}
	if _, err := s.Compute(e.ctx, e.src.ID, e.owner.ID, false); err != nil {
		t.Errorf("a page without shared blocks counts: %v", err)
	}
	if _, err := s.Compute(e.ctx, e.host.ID, e.reader.ID, false); err != nil {
		t.Errorf("someone else is limited too: %v", err)
	}
}

func TestSharedBlockOfANeverOpenedDocumentStaysTheSameBlock(t *testing.T) {
	e := newSharedEnv(t)
	files := func(md string) []pages.File {
		seed, _ := json.Marshal(map[string]string{"markdown": md})
		return templates.Shell(doc.Kind.Name, "Chua mo", seed)
	}
	fresh := e.page(t, e.owner, "Chua mo", files("mot\n\nhai")...)
	e.must(t, e.write(t, e.owner, e.host.ID, sharedOp("x1", "a5", fresh.ID, "b2")))
	if _, err := e.a.pages.NewVersion(e.ctx, e.owner, fresh.ID, 1, files("BI MAT\n\nkhac\n\nmot\n\nhai"), nil); err != nil {
		t.Fatal(err)
	}
	_, out := e.resolve(t, e.ownerSess, e.host.ID)
	if got := texts(out.Shared[fresh.ID+"#b2"]); got != "paragraph:hai" {
		t.Errorf("the shared block became %q", got)
	}

	drafted := e.page(t, e.owner, "Chua mo", files("mot\n\nhai")...)
	if _, err := e.a.liveSrv.DraftStart(e.ctx, e.owner.ID, e.host.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.liveSrv.DraftWrite(e.ctx, e.owner.ID, e.host.ID, []live.Op{sharedOp("x3", "a7", drafted.ID, "b2")}); err != nil {
		t.Fatal(err)
	}
	if seq, _, err := e.a.live.Snapshot(e.ctx, drafted.ID); err != nil || seq == 0 {
		t.Errorf("a block shared in a draft does not store its document: seq %d, %v", seq, err)
	}

	other := e.page(t, e.owner, "Chua mo", files("mot\n\nhai")...)
	if err := e.write(t, e.outsider, e.host.ID, sharedOp("x2", "a6", other.ID, "b2")); err == nil {
		t.Fatal("bound a document the writer cannot open")
	}
	if seq, _, err := e.a.live.Snapshot(e.ctx, other.ID); err != nil || seq != 0 {
		t.Errorf("a refused share stored the document: seq %d, %v", seq, err)
	}
}
