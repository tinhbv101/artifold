package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type clipEnv struct {
	*env
	live *live.Server
}

func newClipEnv(t *testing.T) clipEnv {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	kinds := []live.Kind{live.Board, doc.Kind}
	store := auth.NewStore(d, testCfg.AdminEmail, testCfg.SessionTTL, time.Now)
	ps := pages.NewService(d, store, t.TempDir(),
		pages.Limits{MaxFileBytes: testCfg.MaxFileBytes, MaxVersionBytes: testCfg.MaxVersionBytes, MaxFiles: testCfg.MaxVersionFiles}, live.Markers(kinds), time.Now)
	keys := apikey.NewService(d, store, time.Now)
	liveSrv := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), liveAccess{ps}, testCfg.SigningKey, kinds, time.Now)
	h := New(Deps{Cfg: testCfg, Auth: store, Keys: keys, Pages: ps, Live: liveSrv})
	return clipEnv{&env{t: t, h: h, store: store, keys: keys, ps: ps}, liveSrv}
}

func (e clipEnv) keyClient(email string) client {
	e.t.Helper()
	c := e.signIn(email)
	key, _, err := e.keys.CreateScoped(context.Background(), c.id, "tiện ích", apikey.ScopeClips)
	if err != nil {
		e.t.Fatal(err)
	}
	return client{e.env, c.id, key}
}

func (e clipEnv) livePage(owner client, kind, title string) string {
	return e.page(owner, title, templates.Shell(kind, title, nil))
}

func (e clipEnv) plainPage(owner client, title string) string {
	return e.page(owner, title, []pages.File{{Path: "index.html", Data: []byte("<h1>hi</h1>")}})
}

func (e clipEnv) page(owner client, title string, files []pages.File) string {
	e.t.Helper()
	u, err := e.store.UserByID(context.Background(), owner.id)
	if err != nil {
		e.t.Fatal(err)
	}
	p, err := e.ps.Create(context.Background(), u, title, files)
	if err != nil {
		e.t.Fatal(err)
	}
	return p.ID
}

func (e clipEnv) blocks(uid int64, id string) []doc.Block {
	e.t.Helper()
	v, err := e.live.View(context.Background(), uid, id, doc.Kind.Name)
	if err != nil {
		e.t.Fatal(err)
	}
	return doc.Load(v.Records).Blocks()
}

func pngDataURL(t *testing.T, w, h int) string {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b.Bytes())
}

type clipOut struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	URL  string `json:"url"`
}

func TestClipNeedsAPIKey(t *testing.T) {
	e := newClipEnv(t)
	session := e.signIn("alice@x.com")
	body := map[string]any{"title": "T", "markdown": "chào"}
	for name, c := range map[string]client{"session token": session, "none": {e.env, 0, ""}, "bad key": {e.env, 0, "tp_nope"}} {
		if w := c.do(http.MethodPost, "/api/v1/clips", body); w.Code != http.StatusUnauthorized {
			t.Fatalf("%s: status %d, want 401", name, w.Code)
		}
	}
	keyed := e.keyClient("bob@x.com")
	me := decode[map[string]string](t, keyed.do(http.MethodGet, "/api/v1/clips/whoami", nil), http.StatusOK)
	if me["email"] != "bob@x.com" {
		t.Fatalf("whoami = %v", me)
	}
	if w := session.do(http.MethodGet, "/api/v1/clips/whoami", nil); w.Code != http.StatusUnauthorized {
		t.Fatalf("whoami with session = %d", w.Code)
	}
}

func TestClipNewDocSanitises(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	md := "# Tiêu đề\n\nĐoạn có [liên kết xấu](javascript:alert(1)) và [tốt](https://example.test/a).\n\n" +
		"![ảnh xa](https://example.test/x.png)\n\n![ảnh nhúng](" + pngDataURL(t, 2, 2) + ")\n\n- mục"
	out := decode[clipOut](t, alice.do(http.MethodPost, "/api/v1/clips", map[string]any{
		"title": "  Bài viết  ", "url": "https://example.test/post", "markdown": md}), http.StatusCreated)
	if out.Kind != "doc" || out.URL != testCfg.AppOrigin+"/a/"+out.ID {
		t.Fatalf("out = %+v", out)
	}
	p, err := e.ps.Get(context.Background(), auth.User{ID: alice.id}, out.ID)
	if err != nil || p.Title != "Bài viết" {
		t.Fatalf("page = %+v, %v", p, err)
	}
	blocks := e.blocks(alice.id, out.ID)
	var types []string
	for _, b := range blocks {
		types = append(types, b.Type)
		if b.Type == "image" {
			t.Fatalf("markdown image kept: %+v", b)
		}
		for _, r := range b.Runs {
			if r.A != "" && !doc.ValidHref(r.A) {
				t.Fatalf("bad href kept: %q", r.A)
			}
		}
	}
	if got := strings.Join(types, ","); got != "paragraph,heading,paragraph,paragraph,bullet" {
		t.Fatalf("types = %s", got)
	}
	src := blocks[0].Runs
	if len(src) != 2 || src[1].A != "https://example.test/post" || src[1].T != "Bài viết" {
		t.Fatalf("source line = %+v", src)
	}
	links := map[string]string{}
	for _, r := range blocks[2].Runs {
		links[r.T] = r.A
	}
	if links["liên kết xấu"] != "" || links["tốt"] != "https://example.test/a" {
		t.Fatalf("links = %v", links)
	}
}

func TestClipScreenshotIntoDocAndBoard(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	shot := pngDataURL(t, 1600, 900)
	docID := e.livePage(alice, doc.Kind.Name, "Ghi chép")
	decode[clipOut](t, alice.do(http.MethodPost, "/api/v1/clips", map[string]any{
		"target": docID, "title": "Trang", "image": shot}), http.StatusCreated)
	blocks := e.blocks(alice.id, docID)
	last := blocks[len(blocks)-1]
	if last.Type != "image" || last.Src != shot || last.Alt != "Trang" {
		t.Fatalf("last block = %+v", last)
	}

	boardID := e.livePage(alice, live.Board.Name, "Bảng")
	out := decode[clipOut](t, alice.do(http.MethodPost, "/api/v1/clips", map[string]any{"target": boardID, "image": shot}), http.StatusCreated)
	if out.Kind != "board" {
		t.Fatalf("kind = %q", out.Kind)
	}
	v, err := e.live.View(context.Background(), alice.id, boardID, live.Board.Name)
	if err != nil {
		t.Fatal(err)
	}
	var elemID string
	var order []string
	for _, r := range v.Records {
		switch r.Coll {
		case "elements":
			var el map[string]any
			json.Unmarshal(r.Data, &el)
			if el["type"] != "image" || el["src"] != shot || el["w"].(float64) != 960 || el["h"].(float64) != 540 {
				t.Fatalf("element = %v", el)
			}
			elemID = r.ID
		case "meta":
			var m struct{ Order []string }
			json.Unmarshal(r.Data, &m)
			order = m.Order
		}
	}
	if elemID == "" || len(order) == 0 || order[len(order)-1] != elemID {
		t.Fatalf("element %q, order %v", elemID, order)
	}
	if w := alice.do(http.MethodPost, "/api/v1/clips", map[string]any{"target": boardID, "markdown": "chữ"}); w.Code != http.StatusBadRequest {
		t.Fatalf("text into board = %d", w.Code)
	}
}

func TestClipRejects(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	bob := e.keyClient("bob@x.com")
	docID := e.livePage(alice, doc.Kind.Name, "Riêng")
	tests := []struct {
		name string
		c    client
		body map[string]any
		want int
	}{
		{"empty", alice, map[string]any{"title": "x"}, http.StatusBadRequest},
		{"remote image url", alice, map[string]any{"image": "https://example.test/a.png"}, http.StatusBadRequest},
		{"svg image", alice, map[string]any{"image": "data:image/svg+xml;base64,PHN2Zy8+"}, http.StatusBadRequest},
		{"not an image", alice, map[string]any{"image": "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("nope"))}, http.StatusBadRequest},
		{"image over 200 KB", alice, map[string]any{"image": "data:image/png;base64," + strings.Repeat("A", 210<<10)}, http.StatusBadRequest},
		{"too many blocks", alice, map[string]any{"markdown": strings.Repeat("- a\n", maxClipBlocks+1)}, http.StatusBadRequest},
		{"body too large", alice, map[string]any{"markdown": strings.Repeat("a", clipBodyLimit)}, http.StatusRequestEntityTooLarge},
		{"no access", bob, map[string]any{"target": docID, "markdown": "x"}, http.StatusNotFound},
		{"missing page", alice, map[string]any{"target": "nope", "markdown": "x"}, http.StatusNotFound},
	}
	for _, tc := range tests {
		if w := tc.c.do(http.MethodPost, "/api/v1/clips", tc.body); w.Code != tc.want {
			t.Fatalf("%s: status %d, want %d: %s", tc.name, w.Code, tc.want, w.Body)
		}
	}
	plain := e.plainPage(alice, "Tĩnh")
	if w := alice.do(http.MethodPost, "/api/v1/clips", map[string]any{"target": plain, "markdown": "x"}); w.Code != http.StatusBadRequest {
		t.Fatalf("plain page = %d", w.Code)
	}
	if err := e.ps.SetShare(context.Background(), auth.User{ID: alice.id, Email: "alice@x.com"}, docID, "bob@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if w := bob.do(http.MethodPost, "/api/v1/clips", map[string]any{"target": docID, "markdown": "x"}); w.Code != http.StatusForbidden {
		t.Fatalf("viewer = %d", w.Code)
	}
}

func TestClipRateLimit(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	var last int
	for range clipsPerMinute + 1 {
		last = alice.do(http.MethodPost, "/api/v1/clips", map[string]any{}).Code
	}
	if last != http.StatusTooManyRequests {
		t.Fatalf("status %d, want 429", last)
	}
}

func TestClipTargets(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	bob := e.keyClient("bob@x.com")
	d := e.livePage(alice, doc.Kind.Name, "Sổ tay dự án")
	b := e.livePage(alice, live.Board.Name, "Bảng dự án")
	e.livePage(bob, doc.Kind.Name, "Của Bình")
	e.plainPage(alice, "Trang tĩnh dự án")
	got := decode[struct {
		Targets []struct{ ID, Title, Kind string }
	}](t, alice.do(http.MethodGet, "/api/v1/clips/targets?q=d%E1%BB%B1+%C3%A1n", nil), http.StatusOK)
	ids := map[string]string{}
	for _, x := range got.Targets {
		ids[x.ID] = x.Kind
	}
	if len(ids) != 2 || ids[d] != "doc" || ids[b] != "board" {
		t.Fatalf("targets = %+v", got.Targets)
	}
}

func TestClipEscapedMarkdownStaysText(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	md := "\\# không phải tiêu đề\n\n1\\. a\\*b\\* \\[x\\]\\(javascript:y\\)\n\n\\- không phải mục\n\n\\`\\`\\`"
	out := decode[clipOut](t, alice.do(http.MethodPost, "/api/v1/clips", map[string]any{"markdown": md}), http.StatusCreated)
	var got []string
	for _, b := range e.blocks(alice.id, out.ID)[1:] {
		if b.Type != "paragraph" {
			t.Fatalf("block %+v", b)
		}
		got = append(got, doc.PlainText(b.Runs))
	}
	want := "# không phải tiêu đề|1. a*b* [x](javascript:y)|- không phải mục|```"
	if strings.Join(got, "|") != want {
		t.Fatalf("got %q", got)
	}
}

func TestClipRefusedNewDocLeavesNoPage(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	if w := alice.do(http.MethodPost, "/api/v1/clips", map[string]any{"markdown": strings.Repeat("ư", doc.MaxTextRunes+1)}); w.Code != http.StatusBadRequest {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
	list, err := e.ps.List(context.Background(), auth.User{ID: alice.id}, pages.ListFilter{Tab: pages.TabMine})
	if err != nil || len(list) != 0 {
		t.Fatalf("pages left = %d, %v", len(list), err)
	}
}

func TestClipIntoTrashedPageIsNotFound(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	id := e.livePage(alice, doc.Kind.Name, "Đã xoá")
	if err := e.ps.Delete(context.Background(), auth.User{ID: alice.id}, id); err != nil {
		t.Fatal(err)
	}
	if w := alice.do(http.MethodPost, "/api/v1/clips", map[string]any{"target": id, "markdown": "x"}); w.Code != http.StatusNotFound {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
}

func TestClipOfADecisionKeepsNoNameInItsWords(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	out := decode[clipOut](t, alice.do(http.MethodPost, "/api/v1/clips", map[string]any{"markdown": "> [!DECISION]\n> (@an@example.org, 2026-12-28, proposed)\n> Chữ"}), http.StatusCreated)
	b := e.blocks(alice.id, out.ID)[1]
	if !b.IsDecision() || b.Status != doc.Proposed || doc.PlainText(b.Runs) != "Chữ" {
		t.Fatalf("block = %+v", b)
	}
}

func TestClipListsTheNamesItLeavesOut(t *testing.T) {
	e := newClipEnv(t)
	alice := e.keyClient("alice@x.com")
	out := decode[struct {
		Names []string `json:"names_not_recorded"`
	}](t, alice.do(http.MethodPost, "/api/v1/clips", map[string]any{"markdown": "- [ ] Gọi khách (@khach, 2026-12-31)"}), http.StatusCreated)
	if len(out.Names) != 1 || !strings.Contains(out.Names[0], "khach") {
		t.Fatalf("names = %q", out.Names)
	}
}
