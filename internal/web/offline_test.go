package web

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

func newOfflineEnv(t *testing.T, change func(*Deps)) testEnv {
	t.Helper()
	e := newTestEnv(t)
	kinds := append(slices.Clone(testKinds), doc.Kind, form.Kind)
	e.ps = pages.NewService(e.db, e.store, e.dataDir, e.ps.Limits(), live.Markers(kinds), time.Now)
	e.live = live.NewServer(live.NewStore(e.db, time.Now), e.hub, liveAccess{e.ps, e.store}, testCfg.SigningKey, kinds, time.Now)
	e.deps.Pages, e.deps.Live = e.ps, e.live
	e.deps.Cfg.DataDir = e.dataDir
	if change != nil {
		change(&e.deps)
	}
	e.srv = NewServer(e.deps)
	return e
}

func (c client) createKind(title string, k live.Kind, seed string) pages.Page {
	c.t.Helper()
	files := []pages.File{{Path: "index.html", Data: []byte(`<!doctype html><script src="` + k.Marker + `"></script>`)}}
	if seed != "" {
		files = append(files, pages.File{Path: k.SeedFile, Data: []byte(seed)})
	}
	p, err := c.ps.Create(context.Background(), c.user, title, files)
	if err != nil {
		c.t.Fatal(err)
	}
	if p.LiveKind != k.Name {
		c.t.Fatalf("kind = %q, want %q", p.LiveKind, k.Name)
	}
	return p
}

func (e testEnv) picture(t *testing.T, p pages.Page, data string) {
	t.Helper()
	path := thumbs.Path(e.dataDir, p.ID, p.CurrentVersion)
	if p.LiveKind != "" {
		path = thumbs.LivePath(e.dataDir, p.ID)
		e.thumb.live = true
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

type offlineList struct {
	User  string
	Pages []struct {
		ID, Title, Rev string
		Used           int64
	}
}

func (c client) offline() offlineList {
	c.t.Helper()
	w := c.get("/offline/pages")
	var l offlineList
	if err := json.Unmarshal(w.Body.Bytes(), &l); w.Code != http.StatusOK || err != nil {
		c.t.Fatalf("/offline/pages: %d %s %v", w.Code, w.Body, err)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		c.t.Errorf("Cache-Control = %q", got)
	}
	return l
}

func (l offlineList) titles() string {
	var out []string
	for _, p := range l.Pages {
		out = append(out, p.Title)
	}
	return strings.Join(out, ",")
}

func TestOfflineListFollowsWhatWasOpenedAndPinned(t *testing.T) {
	e := newOfflineEnv(t, nil)
	owner, friend := e.login(t, "owner@x.com"), e.login(t, "friend@x.com")
	first, second, pinned, never := owner.create("First"), owner.create("Second"), owner.create("Pinned"), owner.create("Never")
	owner.get("/a/" + first.ID)
	time.Sleep(2 * time.Millisecond)
	owner.get("/a/" + second.ID)
	if err := e.ps.Pin(context.Background(), owner.user, pinned.ID, true); err != nil {
		t.Fatal(err)
	}
	l := owner.offline()
	if got := l.titles(); got != "Second,First,Pinned" && got != "Pinned,Second,First" {
		t.Errorf("titles = %q (never opened: %s)", got, never.ID)
	}
	if !slices.IsSortedFunc(l.Pages, func(a, b struct {
		ID, Title, Rev string
		Used           int64
	}) int {
		return int(b.Used - a.Used)
	}) {
		t.Errorf("not in order of use: %+v", l.Pages)
	}
	if other := friend.offline(); other.titles() != "" || other.User == l.User || l.User == "" {
		t.Errorf("friend got %+v beside %q", other, l.User)
	}
	if again := owner.offline(); again.User != l.User || again.Pages[0].Rev != l.Pages[0].Rev {
		t.Errorf("not stable: %+v then %+v", l, again)
	}
	if err := e.ps.Rename(context.Background(), owner.user, l.Pages[0].ID, "Renamed"); err != nil {
		t.Fatal(err)
	}
	if again := owner.offline(); again.Pages[0].Rev == l.Pages[0].Rev {
		t.Error("a rename keeps the old copy")
	}
}

func TestOfflineCopiesEndWithAccess(t *testing.T) {
	e := newOfflineEnv(t, nil)
	ctx := context.Background()
	owner, friend, stranger := e.login(t, "owner@x.com"), e.login(t, "friend@x.com"), e.login(t, "stranger@x.com")
	p := owner.createKind("Plan", doc.Kind, `{"markdown":"secret words"}`)
	share := func() {
		if err := e.ps.SetShare(ctx, owner.user, p.ID, "friend@x.com", pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	share()
	friend.get("/a/" + p.ID)
	path := "/offline/a/" + p.ID
	if w := friend.get(path); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "secret words") || friend.offline().titles() != "Plan" {
		t.Fatalf("a reader's copy: %d %s", w.Code, w.Body)
	}
	if w := stranger.get(path); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Plan") {
		t.Errorf("a stranger got %d %s", w.Code, w.Body)
	}
	if err := e.ps.RemoveShare(ctx, owner.user, p.ID, "friend@x.com"); err != nil {
		t.Fatal(err)
	}
	if w := friend.get(path); w.Code != http.StatusNotFound || friend.offline().titles() != "" {
		t.Errorf("after the share ended: %d, list %q", w.Code, friend.offline().titles())
	}
	share()
	owner.get("/a/" + p.ID)
	if err := e.ps.Delete(ctx, owner.user, p.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range []client{owner, friend} {
		if w := c.get(path); w.Code != http.StatusNotFound || c.offline().titles() != "" {
			t.Errorf("trashed, %s: %d, list %q", c.user.Email, w.Code, c.offline().titles())
		}
	}
	for _, path := range []string{path, "/offline/pages", "/offline", "/activity/new"} {
		if w := anonGet(e.srv, path); w.Code != http.StatusFound {
			t.Errorf("signed out %s: %d", path, w.Code)
		}
	}
	if err := e.store.DeleteSession(ctx, friend.sess); err != nil {
		t.Fatal(err)
	}
	if w := friend.get("/offline/pages", "X-Requested-With", "fetch"); w.Code != http.StatusUnauthorized {
		t.Errorf("an ended session: %d", w.Code)
	}
}

func TestOfflineCopyLeavesNoTrace(t *testing.T) {
	e := newOfflineEnv(t, nil)
	owner := e.login(t, "owner@x.com")
	p := owner.createKind("Plan", doc.Kind, `{"markdown":"x"}`)
	e.note(t, owner.user.ID, 0, "comment", p.ID, "c1")
	owner.get("/offline/a/" + p.ID)
	if n, err := e.notes.Unread(context.Background(), owner.user.ID); err != nil || n != 1 {
		t.Errorf("unread = %d, %v", n, err)
	}
	if got := owner.offline().titles(); got != "" {
		t.Errorf("reading a copy counts as opening: %q", got)
	}
}

func TestAnOfflineDecisionHasItsStatusAndDayButNeverThePerson(t *testing.T) {
	e := newOfflineEnv(t, nil)
	owner := e.login(t, "owner@x.com")
	p := owner.createKind("Biên bản", doc.Kind, "")
	facts := `"who":` + strconv.FormatInt(owner.user.ID, 10) + `,"due":"2026-12-31","status":"replaced","newer":"0a1b2c3d-0000-4000-8000-00000000000a#zz"`
	_, err := e.live.Update(t.Context(), owner.user.ID, p.ID, doc.Kind.Name, 20, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{
			{Op: "set", Coll: "blocks", ID: "d1", Data: json.RawMessage(`{"at":"a1","type":"quote","tone":"decision","runs":[{"t":"Hai máy"}],` + facts + `}`)},
			{Op: "set", Coll: "blocks", ID: "d2", Data: json.RawMessage(`{"at":"a2","type":"quote","tone":"decision","runs":[{"t":"Một máy"}]}`)},
			{Op: "set", Coll: "blocks", ID: "d3", Data: json.RawMessage(`{"at":"a3","type":"quote","tone":"note","runs":[{"t":"Khác"}],"status":"proposed"}`)},
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE users SET name = 'Người chốt việc' WHERE id = ?`, owner.user.ID); err != nil {
		t.Fatal(err)
	}
	body := owner.get("/offline/a/" + p.ID).Body.String()
	for _, want := range []string{"<strong>Quyết định</strong>", "(Đã thay thế, <time datetime=\"2026-12-31\">31/12/2026</time>)", "(Đã quyết định)", "Hai máy"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	for _, bad := range []string{"Người chốt việc", "0a1b2c3d", "Đề xuất"} {
		if strings.Contains(body, bad) {
			t.Errorf("the copy holds %q", bad)
		}
	}
}

func TestOfflineDocumentIsPlainEscapedHTML(t *testing.T) {
	e := newOfflineEnv(t, nil)
	owner := e.login(t, "owner@x.com")
	hidden := owner.create("Hidden title")
	pixel := "data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("png"))
	blocks := []any{
		map[string]any{"type": "heading", "level": 2, "runs": []any{map[string]any{"t": "<script>alert(1)</script>"}}},
		map[string]any{"type": "paragraph", "runs": []any{map[string]any{"t": "link", "a": "https://example.test/?a=1&b=2"}, map[string]any{"t": "bold", "b": 1}, map[string]any{"t": "both", "b": 1, "i": 1}}},
		map[string]any{"type": "bullet", "runs": []any{map[string]any{"t": "one"}}},
		map[string]any{"type": "bullet", "runs": []any{map[string]any{"t": "two"}}},
		map[string]any{"type": "check", "checked": 1, "who": owner.user.ID, "due": "2026-12-31", "runs": []any{map[string]any{"t": "done"}}},
		map[string]any{"type": "table", "rows": []any{[]any{[]any{map[string]any{"t": "<b>cell</b>"}}}}},
		map[string]any{"type": "image", "src": pixel, "alt": `a "pixel"`},
		map[string]any{"type": "embed", "page": hidden.ID},
		map[string]any{"type": "code", "runs": []any{map[string]any{"t": "a < b"}}},
	}
	p := owner.createKind(`Plan <img src=x onerror=alert(1)>`, doc.Kind, "")
	keys, err := sheet.NKeysBetween("", "", len(blocks)+2)
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.live.Update(context.Background(), owner.user.ID, p.ID, doc.Kind.Name, 20, func(_ int64, _ []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for i, b := range blocks {
			b := b.(map[string]any)
			b["at"] = keys[i]
			data, err := json.Marshal(b)
			if err != nil {
				return nil, err
			}
			ops = append(ops, live.Op{Op: "set", Coll: "blocks", ID: "n" + strconv.Itoa(i), Data: data})
		}
		return append(ops, live.Op{Op: "set", Coll: "blocks", ID: "sug", Data: json.RawMessage(`{"at":"` + keys[len(blocks)] + `","type":"paragraph","runs":[{"t":"kept"},{"t":"proposed","s":"s1","k":"+"}]}`)},
			live.Op{Op: "set", Coll: "comments", ID: "c1", Data: json.RawMessage(`{"block":"sug","text":"private remark"}`)}), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE users SET name = 'Người giữ việc' WHERE id = ?`, owner.user.ID); err != nil {
		t.Fatal(err)
	}
	w := owner.get("/offline/a/" + p.ID)
	body := w.Body.String()
	if !strings.Contains(body, `class="auto-dark"`) {
		t.Error("the copy does not follow the device's dark mode")
	}
	for _, want := range []string{"&lt;script&gt;alert(1)&lt;/script&gt;", `href="https://example.test/?a=1&amp;b=2"`, "&lt;b&gt;cell&lt;/b&gt;", `src="` + pixel + `"`, "a &lt; b", "kept", `<time datetime="2026-12-31">31/12/2026</time>`, "Người giữ việc", "&lt;img src=x"} {
		if !strings.Contains(body, want) {
			t.Errorf("no %q in %s", want, body)
		}
	}
	for _, bad := range []string{"<script", "<iframe", "<b>", "<img src=x", "Hidden title", hidden.ID, "proposed", "private remark", "ZgotmplZ", "csrf", owner.user.Email, " style=", "/t/"} {
		if strings.Contains(body, bad) {
			t.Errorf("the copy holds %q: %s", bad, body)
		}
	}
	if strings.Count(body, "<ul") != 2 {
		t.Errorf("lists are not grouped: %s", body)
	}
	for zone, want := range map[string]string{"Asia/Ho_Chi_Minh": time.Now().UTC().Add(7 * time.Hour).Format("02/01/2006"), "../../etc/passwd": " UTC", "": " UTC"} {
		got := owner.get("/offline/a/" + p.ID + "?tz=" + url.QueryEscape(zone)).Body.String()
		if !strings.Contains(got, want) || strings.Contains(got, " UTC") != (want == " UTC") {
			t.Errorf("time zone %q: no %q", zone, want)
		}
	}
	if csp := w.Header().Get("Content-Security-Policy"); csp != "default-src 'none'; style-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'" {
		t.Errorf("CSP = %q", csp)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	owner.get("/a/" + p.ID)
	rev := owner.offline().Pages[0].Rev
	if _, err := e.live.Update(context.Background(), owner.user.ID, p.ID, doc.Kind.Name, 20, func(_ int64, _ []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "blocks", ID: "more", Data: json.RawMessage(`{"at":"` + keys[len(blocks)+1] + `","type":"paragraph","runs":[{"t":"more"}]}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if owner.offline().Pages[0].Rev == rev {
		t.Error("an edit keeps the old copy")
	}
}

func TestOfflineOtherKindsAreTheirPicture(t *testing.T) {
	e := newOfflineEnv(t, nil)
	owner := e.login(t, "owner@x.com")
	plain, board, bare := owner.create("Site"), owner.createKind("Board", live.Board, ""), owner.create("No picture yet")
	e.picture(t, plain, "plain-jpeg")
	e.picture(t, board, "board-jpeg")
	for p, want := range map[string]string{plain.ID: "plain-jpeg", board.ID: "board-jpeg"} {
		w := owner.get("/offline/a/" + p)
		if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString([]byte(want))) || strings.Contains(body, "<h1>hi</h1>") {
			t.Errorf("%s: %d %s", want, w.Code, body)
		}
	}
	if w := owner.get("/offline/a/" + bare.ID); w.Code != http.StatusNotFound {
		t.Errorf("without a picture: %d", w.Code)
	}
	e.thumb.has = false
	owner.get("/a/" + bare.ID)
	if got := owner.offline().titles(); got != "" {
		t.Errorf("listed without a picture: %q", got)
	}
}

func TestOfflineNeverKeepsFormsAnswersOrGuests(t *testing.T) {
	e := newOfflineEnv(t, nil)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	survey, answers, open := owner.createKind("Survey", form.Kind, ""), owner.createSheet("Answers"), owner.create("Open")
	if _, err := e.db.Exec(`INSERT INTO form_sheets(form_id, sheet_id) VALUES (?, ?)`, survey.ID, answers.ID); err != nil {
		t.Fatal(err)
	}
	for _, p := range []pages.Page{survey, answers, open} {
		e.picture(t, p, "jpeg")
		owner.get("/a/" + p.ID)
	}
	if got := owner.offline().titles(); got != "Open" {
		t.Errorf("listed %q", got)
	}
	for _, p := range []pages.Page{survey, answers} {
		if w := owner.get("/offline/a/" + p.ID); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p.Title, w.Code)
		}
	}
	if err := e.ps.InviteGuest(ctx, owner.user, open.ID, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	g := e.loginGuest(t, "guest@out.test")
	for _, path := range []string{"/offline", "/offline/pages", "/offline/a/" + open.ID, "/activity/new"} {
		if w := g.get(path); w.Code != http.StatusNotFound {
			t.Errorf("guest %s: %d", path, w.Code)
		}
	}
	if body := g.get("/").Body.String(); !strings.Contains(body, " data-clear>") || strings.Contains(body, "manifest") {
		t.Error("a guest's page does not clear the copies of the person before")
	}
}

func TestServiceWorkerAndManifest(t *testing.T) {
	e := newOfflineEnv(t, nil)
	w := anonGet(e.srv, "/sw")
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-cache" || w.Header().Get("Content-Type") != "text/javascript; charset=utf-8" ||
		w.Header().Get("Content-Security-Policy") != appCSP || w.Header().Get("Service-Worker-Allowed") != "" {
		t.Errorf("worker: %d %v", w.Code, w.Header())
	}
	if !strings.HasPrefix(w.Body.String(), `var VERSION = "`+assetVersion+`";`) || !strings.Contains(w.Body.String(), "notificationclick") {
		t.Errorf("sw.js = %.80s", w.Body)
	}
	m := anonGet(e.srv, "/manifest.webmanifest")
	var man struct {
		Name, Start_url, Scope, Display string
		Icons                           []struct{ Src, Sizes, Type, Purpose string }
	}
	if err := json.Unmarshal(m.Body.Bytes(), &man); err != nil || m.Header().Get("Content-Type") != "application/manifest+json" || man.Name != "Artifold" || man.Start_url != "/" || man.Scope != "/" || man.Display != "standalone" {
		t.Fatalf("manifest: %v %s %v", m.Header(), m.Body, err)
	}
	purposes := ""
	for _, i := range man.Icons {
		if ic := anonGet(e.srv, i.Src); ic.Code != http.StatusOK || ic.Header().Get("Content-Type") != i.Type {
			t.Errorf("%s: %d %s", i.Src, ic.Code, ic.Header().Get("Content-Type"))
		}
		purposes += i.Sizes + i.Purpose + " "
	}
	if purposes != "192x192any 512x512any 512x512maskable " {
		t.Errorf("icons: %s", purposes)
	}
	u := e.login(t, "owner@x.com")
	body := u.get("/").Body.String()
	key := u.offline().User
	if !strings.Contains(body, `<link rel="manifest" href="/manifest.webmanifest">`) || !strings.Contains(body, `data-user="`+key+`"></script>`) {
		t.Error("a member's page does not start the worker")
	}
	if login := anonGet(e.srv, "/login").Body.String(); !strings.Contains(login, " data-clear>") {
		t.Error("the sign-in page does not clear copies")
	}
	shell := u.get("/offline").Body.String()
	if !strings.Contains(shell, "data-offline-list") || strings.Contains(shell, u.user.Email) || strings.Contains(shell, "csrf") {
		t.Errorf("offline list = %s", shell)
	}
	for _, asset := range regexp.MustCompile(`(?:src|href)="(/static/[^"?]+)`).FindAllStringSubmatch(shell, -1) {
		if !strings.Contains(w.Body.String(), `"`+asset[1]+`"`) {
			t.Errorf("the worker does not keep %s, which the offline list needs", asset[1])
		}
	}
}

func TestPublicPagesKeepNothingOffline(t *testing.T) {
	e := newOfflineEnv(t, nil)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Open")
	m := publicURL.FindStringSubmatch(owner.form("/a/"+p.ID+"/public", url.Values{"on": {"1"}}).Body.String())
	if m == nil {
		t.Fatal("no public link")
	}
	if body := owner.get("/p/" + m[1]).Body.String(); strings.Contains(body, "offline.js") || strings.Contains(body, "manifest") {
		t.Error("a public page starts or clears offline copies")
	}
}

func TestOfflineKillSwitch(t *testing.T) {
	e := newOfflineEnv(t, func(d *Deps) { d.Cfg.OfflineOff = true })
	body := anonGet(e.srv, "/sw").Body.String()
	if !strings.Contains(body, "Promise.race") || !strings.Contains(body, "unregister()") || strings.Contains(body, `"fetch"`) {
		t.Errorf("sw.js = %s", body)
	}
	u := e.login(t, "owner@x.com")
	for _, path := range []string{"/offline", "/offline/pages", "/offline/a/" + u.create("P").ID, "/activity/new"} {
		if w := u.get(path); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	for _, page := range []string{u.get("/").Body.String(), anonGet(e.srv, "/login").Body.String()} {
		if !strings.Contains(page, " data-off>") || strings.Contains(page, "data-user=") {
			t.Error("pages do not remove the worker")
		}
	}
	if strings.Contains(u.get("/keys").Body.String(), "data-offline-settings") {
		t.Error("settings still offer offline copies")
	}
}

func TestNewActivitySaysNoMoreThanPush(t *testing.T) {
	e := newOfflineEnv(t, nil)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	friend, err := e.store.UpsertUser(ctx, "friend@x.com", "Bình", "")
	if err != nil {
		t.Fatal(err)
	}
	p := owner.create("Plan")
	if _, err := e.ps.AddComment(ctx, owner.user, p.ID, "private words"); err != nil {
		t.Fatal(err)
	}
	e.note(t, owner.user.ID, friend.ID, "mention", p.ID, "c1")
	type news struct {
		User  string
		Last  int64
		Items []struct {
			ID               int64
			Title, Body, URL string
		}
	}
	ask := func(after string) (n news) {
		t.Helper()
		w := owner.get("/activity/new?after=" + after)
		if err := json.Unmarshal(w.Body.Bytes(), &n); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %s %v", w.Code, w.Body, err)
		}
		if strings.Contains(w.Body.String(), "private words") {
			t.Errorf("shows page text: %s", w.Body)
		}
		return n
	}
	first := ask("")
	if len(first.Items) != 0 || first.Last == 0 || first.User != owner.offline().User {
		t.Fatalf("the first answer only sets the mark: %+v", first)
	}
	got := ask("0")
	if len(got.Items) != 1 || got.Items[0].Title != "Plan" || got.Items[0].Body != "Bình nhắc bạn" || got.Items[0].URL != "/a/"+p.ID+"#comments" {
		t.Fatalf("items = %+v", got.Items)
	}
	if n, err := e.notes.Unread(ctx, owner.user.ID); err != nil || n != 1 {
		t.Errorf("asking marks notes read: %d %v", n, err)
	}
	if err := e.notes.MarkRead(ctx, owner.user.ID, nil); err != nil {
		t.Fatal(err)
	}
	if got := ask("0"); len(got.Items) != 0 || got.Last != first.Last {
		t.Errorf("read notes come back: %+v", got)
	}
	if w := owner.get("/activity/new?after=x"); w.Code != http.StatusBadRequest {
		t.Errorf("bad mark: %d", w.Code)
	}
}

func TestOfflineDocumentShowsCalloutsCodeAndFoldingSections(t *testing.T) {
	e := newOfflineEnv(t, nil)
	owner := e.login(t, "owner@x.com")
	seed, _ := json.Marshal(map[string]string{"markdown": "# Mở <!-- fold:open -->\n\ntrong mở\n\n## Đóng <!-- fold:closed -->\n\ntrong đóng\n\n# Sau\n\n> [!WARNING]\n> Coi chừng\n\n```go\na := 1\n```\n\n```mermaid\nflowchart LR\nA-->B\n```\n\n```math\n\\frac{a}{b}\n```"})
	p := owner.createKind("Plan", doc.Kind, string(seed))
	body := owner.get("/offline/a/" + p.ID).Body.String()
	at := -1
	for _, want := range []string{"<details open>", "Mở", "trong mở", "<details>", "Đóng", "trong đóng", "</details>", "</details>", "Sau", "Cảnh báo", "Coi chừng", ">go<", "a := 1", "Sơ đồ", "A--&gt;B", "Công thức", `\frac{a}{b}`} {
		i := strings.Index(body[at+1:], want)
		if i < 0 {
			t.Fatalf("no %q in order in %s", want, body)
		}
		at += 1 + i
	}
	if strings.Count(body, "<details") != 2 {
		t.Errorf("folding sections: %s", body)
	}
}
