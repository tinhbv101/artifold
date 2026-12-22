package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

var liveKinds = []string{"board", "sheet", "design", "doc", "tasks", "form", "db", "dashboard"}

func ordinaryPage() []pages.File {
	return []pages.File{{Path: "index.html", Data: []byte("<p>trang thường</p>")}}
}

func (e claimEnv) opened(t *testing.T, u auth.User, kind string) pages.Page {
	t.Helper()
	p := e.page(t, u, kind, templates.Shell(kind, kind, nil)...)
	if _, err := e.a.liveSrv.View(context.Background(), u.ID, p.ID, kind); err != nil {
		t.Fatal(err)
	}
	if seq, err := e.a.live.Seq(context.Background(), p.ID); err != nil || seq == 0 {
		e.write(t, u, p.ID, kind)
	}
	return p
}

var firstRecord = map[string]live.Op{
	"board":     {Op: "set", Coll: "elements", ID: "e1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"text":"a"}`)},
	"dashboard": {Op: "set", Coll: "cards", ID: "c1", Data: json.RawMessage(`{"type":"text","x":0,"y":0,"w":2,"h":2,"title":"a"}`)},
	"sheet":     {Op: "set", Coll: "rows", ID: "x1", Data: json.RawMessage(`{"pos":"a0"}`)},
}

func (e claimEnv) write(t *testing.T, u auth.User, page, kind string) {
	t.Helper()
	op, ok := firstRecord[kind]
	if !ok {
		t.Fatalf("%s page has no data after its first open", kind)
	}
	if kind == sheet.Kind.Name {
		if _, err := e.a.liveSrv.Update(context.Background(), u.ID, page, kind, 10, func(_ int64, recs []live.Record) ([]live.Op, error) {
			return sheet.Expand(sheet.Load(recs), []sheet.A1Op{{Set: "A1", Input: 1}}, func() string { return "x1" })
		}); err != nil {
			t.Fatal(err)
		}
		return
	}
	e.edit(t, u, page, kind, op)
}

func (e claimEnv) records(t *testing.T, page string) string {
	t.Helper()
	_, recs, err := e.a.live.Snapshot(context.Background(), page)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(recs)
	return string(b)
}

func TestLiveDataBelongsToOneKind(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	u, _ := e.user(t, "owner@example.com")
	for _, from := range liveKinds {
		p := e.opened(t, u, from)
		before := e.records(t, p.ID)
		version := 1
		publish := func(files []pages.File) error {
			got, err := e.a.pages.NewVersion(ctx, u, p.ID, version, files, nil)
			if err == nil {
				version = got.CurrentVersion
			}
			return err
		}
		refuseOthers := func(state string) {
			t.Helper()
			for _, to := range liveKinds {
				if to == from {
					continue
				}
				if err := publish(templates.Shell(to, "x", nil)); !errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), "tạo trang mới") {
					t.Errorf("%s %s to %s = %v", from, state, to, err)
				}
			}
		}
		refuseOthers("directly")
		if err := publish(templates.Shell(from, "mới", nil)); err != nil {
			t.Errorf("%s keeps its kind: %v", from, err)
		}
		if err := publish(ordinaryPage()); err != nil {
			t.Fatalf("%s to plain: %v", from, err)
		}
		if got := e.records(t, p.ID); got != "[]" {
			t.Errorf("a plain page serves its old %s data: %s", from, got)
		}
		refuseOthers("through a plain page")
		if err := publish(templates.Shell(from, "lại", nil)); err != nil {
			t.Errorf("plain back to %s: %v", from, err)
		}
		if got := e.records(t, p.ID); got != before {
			t.Errorf("%s data changed on the way: %s, was %s", from, got, before)
		}
	}
}

func TestRestoredVersionKeepsTheKind(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	u, _ := e.user(t, "owner@example.com")
	p := e.page(t, u, "Bảng", templates.Shell(live.Board.Name, "Bảng", nil)...)
	if _, err := e.a.pages.NewVersion(ctx, u, p.ID, 1, templates.Shell(dashboard.Kind.Name, "Số", nil), nil); err != nil {
		t.Fatalf("a page without data cannot change kind: %v", err)
	}
	e.write(t, u, p.ID, dashboard.Kind.Name)
	if _, err := e.a.pages.RestoreVersion(ctx, u, p.ID, 1); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("restoring the board version = %v", err)
	}
	if got, _ := e.a.pages.Get(ctx, u, p.ID); got.CurrentVersion != 2 || got.LiveKind != dashboard.Kind.Name {
		t.Errorf("page after a refused restore = %+v", got)
	}
}

func versionBody(t *testing.T, base int, html string) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if err := mw.WriteField("base_version", strconv.Itoa(base)); err != nil {
		t.Fatal(err)
	}
	fw, err := mw.CreateFormFile("files", "index.html")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(html)); err != nil {
		t.Fatal(err)
	}
	mw.Close()
	return &b, mw.FormDataContentType()
}

func TestWebAndAPIRefuseAnotherKind(t *testing.T) {
	e := newClaimEnv(t)
	u, sess := e.user(t, "owner@example.com")
	web := user{t, e.a.handler, e.key, sess}
	p := e.page(t, u, "Bảng", templates.Shell(live.Board.Name, "Bảng", nil)...)
	if _, err := e.a.pages.NewVersion(context.Background(), u, p.ID, 1, templates.Shell(dashboard.Kind.Name, "Số", nil), nil); err != nil {
		t.Fatal(err)
	}
	e.write(t, u, p.ID, dashboard.Kind.Name)
	board := string(templates.Shell(live.Board.Name, "Bảng", nil)[0].Data)
	body, ct := versionBody(t, 2, board)
	if w := web.do(http.MethodPost, "/a/"+p.ID+"/versions", body, ct); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "tạo trang mới") {
		t.Errorf("web upload = %d", w.Code)
	}
	if w := web.form("/a/"+p.ID+"/versions/1/restore", url.Values{}); w.Code != http.StatusBadRequest {
		t.Errorf("web restore = %d", w.Code)
	}
	api := func(path, ctype string, body *bytes.Buffer) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/api/v1/pages/"+p.ID+path, body)
		r.Host = appHost
		r.Header.Set("Authorization", "Bearer "+sess)
		r.Header.Set("Content-Type", ctype)
		w := httptest.NewRecorder()
		e.a.handler.ServeHTTP(w, r)
		return w
	}
	body, ct = versionBody(t, 2, board)
	if w := api("/versions", ct, body); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "error") {
		t.Errorf("API upload = %d %s", w.Code, w.Body)
	}
	if w := api("/versions/1/restore", "application/json", &bytes.Buffer{}); w.Code != http.StatusBadRequest {
		t.Errorf("API restore = %d %s", w.Code, w.Body)
	}
}

func TestBoardCannotPrepareADashboard(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	own, _ := e.user(t, "owner@example.com")
	mal, malSess := e.user(t, "mal@example.com")
	secret := e.sheet(t, own, sheet.A1Op{Set: "A1", Input: 777})
	dash := e.page(t, own, "Bảng", templates.Shell(dashboard.Kind.Name, "Bảng", nil)...)
	e.share(t, own, dash.ID, mal, pages.RoleEdit)
	if _, err := e.a.pages.NewVersion(ctx, mal, dash.ID, 1, templates.Shell(live.Board.Name, "Bảng", nil), nil); !errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("an editor changed the kind of an unused dashboard: %v", err)
	}
	if _, err := e.a.pages.NewVersion(ctx, own, dash.ID, 1, templates.Shell(live.Board.Name, "Bảng", nil), nil); err != nil {
		t.Fatal(err)
	}
	lt := e.tokens(t, malSess, dash.ID)["live"]
	for coll, body := range map[string]string{
		"cards":    `{"ops":[{"op":"set","coll":"cards","id":"c9","data":{"type":"kpi","x":0,"y":0,"w":3,"h":2,"by":` + strconv.FormatInt(own.ID, 10) + `,"source":{"page":"` + secret.ID + `","kind":"sheet","range":"A1:A3","agg":"sum"}}}]}`,
		"settings": `{"ops":[{"op":"set","coll":"settings","id":"main","data":{"public":1}}]}`,
	} {
		if status, out := e.call(t, contentHost, "POST", "/t/"+lt+"/_live/ops", "", body); status != http.StatusConflict {
			t.Errorf("a board stored %s: %d %s", coll, status, out)
		}
	}
	if status, out := e.call(t, contentHost, "POST", "/t/"+lt+"/_live/ops", "", `{"ops":[{"op":"set","coll":"elements","id":"e1","data":{"type":"text","x":0,"y":0,"text":"a"}}]}`); status != http.StatusOK {
		t.Fatalf("board write = %d %s", status, out)
	}
	if _, err := e.a.pages.NewVersion(ctx, mal, dash.ID, 2, templates.Shell(dashboard.Kind.Name, "Bảng", nil), nil); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("board data became a dashboard: %v", err)
	}
}

func TestEveryKindRefusesAndIgnoresUnknownCollections(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	u, _ := e.user(t, "owner@example.com")
	raw, err := db.Open(filepath.Join(e.cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	for _, name := range liveKinds {
		k, ok := e.a.liveSrv.Kind(name)
		if !ok || len(k.Colls) == 0 {
			t.Errorf("%s defines no collections", name)
			continue
		}
		p := e.opened(t, u, name)
		before := e.records(t, p.ID)
		var refused *live.RefusedError
		if _, err := e.a.liveSrv.EditAsSystem(ctx, p.ID, name, 1, func(int64, []live.Record) ([]live.Op, error) {
			return []live.Op{{Op: "set", Coll: "stray", ID: "x", Data: json.RawMessage(`{"a":1}`)}}, nil
		}); !errors.As(err, &refused) {
			t.Errorf("%s stored an unknown collection: %v", name, err)
		}
		if _, err := raw.Exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?, 'stray', 'x', '{"a":1}', 1, 1, 1)`, p.ID); err != nil {
			t.Fatal(err)
		}
		if got := e.records(t, p.ID); got != before {
			t.Errorf("%s serves an unknown collection: %s", name, got)
		}
		if _, recs, err := e.a.live.Since(ctx, p.ID, 0); err != nil || strings.Contains(string(mustJSON(t, recs)), "stray") {
			t.Errorf("%s replays an unknown collection: %v", name, err)
		}
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestKindChangeRacesWithAWrite(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	u, _ := e.user(t, "owner@example.com")
	for range 30 {
		p := e.page(t, u, "Đua", templates.Shell(live.Board.Name, "Đua", nil)...)
		var wg sync.WaitGroup
		var wrote, moved error
		wg.Go(func() {
			_, wrote = e.a.liveSrv.Update(ctx, u.ID, p.ID, live.Board.Name, 1, func(int64, []live.Record) ([]live.Op, error) { return []live.Op{firstRecord["board"]}, nil })
		})
		wg.Go(func() {
			_, moved = e.a.pages.NewVersion(ctx, u, p.ID, 1, templates.Shell(dashboard.Kind.Name, "Đua", nil), nil)
		})
		wg.Wait()
		if (wrote == nil) == (moved == nil) {
			t.Fatalf("write %v and kind change %v: exactly one must win", wrote, moved)
		}
	}
}

func TestDraftBindsItsPageToDocuments(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	u, _ := e.user(t, "owner@example.com")
	p := e.page(t, u, "Tài liệu", templates.Shell(doc.Kind.Name, "Tài liệu", nil)...)
	if _, err := e.a.liveSrv.DraftStart(ctx, u.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.pages.NewVersion(ctx, u, p.ID, 1, templates.Shell(live.Board.Name, "x", nil), nil); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a page with a draft changed kind: %v", err)
	}
	if _, err := e.a.pages.NewVersion(ctx, u, p.ID, 1, ordinaryPage(), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.liveSrv.DraftRead(ctx, u.ID, p.ID); err == nil {
		t.Error("a plain page still opens the draft")
	}
	if _, err := e.a.pages.NewVersion(ctx, u, p.ID, 2, templates.Shell(doc.Kind.Name, "Tài liệu", nil), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.liveSrv.DraftRead(ctx, u.ID, p.ID); err != nil {
		t.Errorf("the draft is lost after the page is a document again: %v", err)
	}
}

func TestFirstLiveVersionBindsThePage(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	editor, _ := e.user(t, "editor@example.com")
	board, dash := templates.Shell(live.Board.Name, "Bảng", nil), templates.Shell(dashboard.Kind.Name, "Số", nil)
	version := map[string]int{}
	publish := func(u auth.User, id string, files []pages.File) error {
		p, err := e.a.pages.NewVersion(ctx, u, id, max(version[id], 1), files, nil)
		if err == nil {
			version[id] = p.CurrentVersion
		}
		return err
	}
	refused := func(what string, err error) {
		t.Helper()
		if !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s = %v, want refused", what, err)
		}
	}
	allowed := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Errorf("%s = %v", what, err)
		}
	}
	made := e.page(t, owner, "Số", dash...)
	e.share(t, owner, made.ID, editor, pages.RoleEdit)
	refused("editor switches a new page", publish(editor, made.ID, board))
	allowed("editor makes it plain", publish(editor, made.ID, ordinaryPage()))
	refused("editor switches through a plain page", publish(editor, made.ID, board))
	allowed("owner corrects the kind", publish(owner, made.ID, board))
	refused("editor switches it back", publish(editor, made.ID, dash))
	allowed("editor keeps the corrected kind", publish(editor, made.ID, board))
	e.write(t, editor, made.ID, live.Board.Name)
	refused("owner switches a page with data", publish(owner, made.ID, dash))

	plain := e.page(t, owner, "Trang", ordinaryPage()...)
	e.share(t, owner, plain.ID, editor, pages.RoleEdit)
	allowed("editor publishes the first live version", publish(editor, plain.ID, dash))
	refused("editor changes it after that", publish(editor, plain.ID, board))

	drafted := e.page(t, owner, "Tài liệu", templates.Shell(doc.Kind.Name, "Tài liệu", nil)...)
	if _, err := e.a.liveSrv.DraftStart(ctx, owner.ID, drafted.ID); err != nil {
		t.Fatal(err)
	}
	refused("owner switches a page with a draft", publish(owner, drafted.ID, board))
}
