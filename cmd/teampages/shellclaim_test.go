package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/content"
	livedb "teampages/internal/live/db"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type claimEnv struct {
	a   app
	key []byte
	cfg config.Config
	srv *httptest.Server
}

func newClaimEnv(t *testing.T) claimEnv {
	t.Helper()
	a, cfg := newTestApp(t)
	srv := httptest.NewServer(a.handler)
	t.Cleanup(func() { a.hub.Shutdown(); srv.Close() })
	return claimEnv{a, cfg.SigningKey, cfg, srv}
}

func (e claimEnv) user(t *testing.T, email string) (auth.User, string) {
	t.Helper()
	ctx := context.Background()
	if err := e.a.store.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := e.a.store.UpsertUser(ctx, email, "", "")
	if err != nil {
		t.Fatal(err)
	}
	sess, err := e.a.store.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	return u, sess
}

func (e claimEnv) page(t *testing.T, u auth.User, title string, files ...pages.File) pages.Page {
	t.Helper()
	p, err := e.a.pages.Create(context.Background(), u, title, files)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e claimEnv) call(t *testing.T, host, method, path, bearer, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Host = host
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(b)
}

func (e claimEnv) frameToken(t *testing.T, bearer, pageID string) string {
	t.Helper()
	status, body := e.call(t, appHost, "GET", "/api/v1/pages/"+pageID+"/frame-url", bearer, "")
	var out struct{ URL string }
	if status != 200 || json.Unmarshal([]byte(body), &out) != nil {
		t.Fatalf("frame-url = %d %s", status, body)
	}
	return tokenIn(t, out.URL)
}

func tokenIn(t *testing.T, contentURL string) string {
	t.Helper()
	u, err := url.Parse(contentURL)
	if err != nil {
		t.Fatal(err)
	}
	tok, _, _ := strings.Cut(strings.TrimPrefix(u.Path, "/t/"), "/")
	return tok
}

func (e claimEnv) hello(t *testing.T, tok, route string) (int, map[string]any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", e.srv.URL+"/t/"+tok+"/_live/"+route, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = contentHost
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			m := map[string]any{}
			if err := json.Unmarshal([]byte(d), &m); err != nil {
				t.Fatal(err)
			}
			return res.StatusCode, m
		}
	}
	return res.StatusCode, nil
}

const authorScript = `<script>/* author script */</script>`

func scripted(files []pages.File) []pages.File {
	out := append([]pages.File{}, files...)
	out[0].Data = append(append([]byte{}, out[0].Data...), authorScript...)
	return out
}

func TestRefsRefuseAPageWithItsAuthorsScript(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	mal, malSess := e.user(t, "mal@example.com")
	vic, vicSess := e.user(t, "vic@example.com")
	files, err := templates.Files("co-so-du-lieu")
	if err != nil {
		t.Fatal(err)
	}
	secret := e.page(t, vic, "Lương", files...)
	trap := e.page(t, mal, "Bẫy", scripted(files)...)
	if err := e.a.pages.SetShare(ctx, mal, trap.ID, vic.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	refs := func(tok string) int {
		status, _ := e.call(t, contentHost, "GET", "/t/"+tok+"/_live/refs?page="+secret.ID, "", "")
		return status
	}
	tok := e.frameToken(t, vicSess, trap.ID)
	_, h := e.hello(t, tok, "stream")
	lt, _ := h["liveToken"].(string)
	if lt == "" {
		t.Fatal("ordinary live reading stopped working on a scripted page")
	}
	_, renewed := e.hello(t, lt, "stream")
	for name, tk := range map[string]string{"frame": tok, "live": lt, "renewed live": renewed["liveToken"].(string)} {
		if s := refs(tk); s != http.StatusForbidden {
			t.Errorf("%s token of a scripted page read the viewer's database: %d", name, s)
		}
	}
	if _, err := e.a.pages.NewVersion(ctx, mal, trap.ID, 1, files, nil); err != nil {
		t.Fatal(err)
	}
	if s := refs(tok); s != http.StatusForbidden {
		t.Errorf("the old scripted version gained the claim from a clean new version: %d", s)
	}
	clean := e.frameToken(t, vicSess, trap.ID)
	_, h = e.hello(t, clean, "stream")
	for name, tk := range map[string]string{"frame": clean, "live": h["liveToken"].(string)} {
		if s := refs(tk); s != http.StatusOK {
			t.Errorf("%s token of a pure page = %d", name, s)
		}
	}
	if s := refs(e.frameToken(t, malSess, trap.ID)); s != http.StatusForbidden {
		t.Errorf("a viewer without access to the target = %d", s)
	}
}

func TestShellClaimFollowsTheServedVersion(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	u, sess := e.user(t, "owner@example.com")
	shell := func(tok string) bool {
		ct, err := content.Verify(e.key, tok, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return ct.Shell
	}
	for _, tpl := range templates.List() {
		files, err := templates.Files(tpl.Name)
		if err != nil {
			t.Fatal(err)
		}
		p := e.page(t, u, tpl.Title, files...)
		if !shell(e.frameToken(t, sess, p.ID)) {
			t.Errorf("template %s (%s) has no claim", tpl.Name, tpl.Kind)
		}
		if _, err := e.a.pages.NewVersion(ctx, u, p.ID, 1, scripted(files), nil); err != nil {
			t.Fatal(err)
		}
		if shell(e.frameToken(t, sess, p.ID)) {
			t.Errorf("scripted %s has the claim", tpl.Name)
		}
	}
	for _, tpl := range templates.List() {
		p := e.page(t, u, tpl.Kind, templates.Shell(tpl.Kind, `</title><script>x()</script> "A" & B's <b>`, nil)...)
		if !shell(e.frameToken(t, sess, p.ID)) {
			t.Errorf("a %s page made by the app with markup in its title has no claim", tpl.Kind)
		}
	}
	base := templates.Shell(livedb.Kind.Name, "Dữ liệu", nil)
	for name, tc := range map[string]struct {
		file string
		want bool
	}{"image": {"anh.png", true}, "json": {"db.json", true}, "html": {"khac.html", false}, "nested html": {"a/b.HTM", false}, "svg": {"hinh.svg", false}} {
		p := e.page(t, u, name, append(append([]pages.File{}, base...), pages.File{Path: tc.file, Data: []byte("{}")})...)
		if got := shell(e.frameToken(t, sess, p.ID)); got != tc.want {
			t.Errorf("version with an extra %s file: claim %v, want %v", name, got, tc.want)
		}
	}
}
