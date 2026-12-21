package web

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/notion"
	"teampages/internal/pages"
	"teampages/internal/semantic"
)

var semVocab = []string{"mèo", "ngân sách", "lương"}

type fakeEmbedder struct {
	mu    sync.Mutex
	texts []string
}

func (f *fakeEmbedder) Embed(_ context.Context, _, _ string, _ int, texts []string) ([][]float32, error) {
	f.mu.Lock()
	f.texts = append(f.texts, texts...)
	f.mu.Unlock()
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v := make([]float32, len(semVocab)+1)
		v[len(semVocab)] = 0.01
		for j, w := range semVocab {
			v[j] = float32(strings.Count(strings.ToLower(t), w))
		}
		out[i] = v
	}
	return out, nil
}

func (f *fakeEmbedder) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.texts)
}

type semEnv struct {
	testEnv
	sem  *semantic.Service
	emb  *fakeEmbedder
	llm  *fakeLLM
	ai   *ai.Service
	body map[string]string
}

func newSemanticEnv(t *testing.T) *semEnv {
	t.Helper()
	e := newTestEnv(t)
	sealer, err := notion.NewSealer(testCfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	llm := &fakeLLM{reply: "Mèo tên Mướp [1]."}
	svc := ai.NewService(ai.NewStore(e.db, sealer, time.Now), ai.Guard{}, func(context.Context, string) (string, string, error) { return "", "", nil }, time.Now)
	svc.NewProvider = func(ai.Cred) (ai.Provider, error) { return llm, nil }
	emb := &fakeEmbedder{}
	svc.NewEmbedder = func(ai.Cred) (ai.Embedder, error) { return emb, nil }
	env := &semEnv{testEnv: e, emb: emb, llm: llm, ai: svc, body: map[string]string{}}
	var mu sync.Mutex
	render := func(ctx context.Context, id string) (string, string, bool, error) {
		mu.Lock()
		body, ok := env.body[id]
		mu.Unlock()
		return "Trang " + id, body, ok, nil
	}
	access := func(ctx context.Context, uid int64, id string) (bool, error) {
		_, err := e.ps.Access(ctx, uid, id)
		if errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) {
			return false, nil
		}
		return err == nil, err
	}
	env.sem = semantic.New(e.db, svc, access, render, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { env.sem.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	env.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Keys: e.keys, Pages: e.ps, Notify: e.notes, Monitor: e.mon, AI: svc,
		Semantic: env.sem, LiveLabels: map[string]string{}})
	return env
}

func (e *semEnv) waitBuilt(t *testing.T, uid int64) semantic.Status {
	t.Helper()
	for i := 0; i < 200; i++ {
		st, err := e.sem.Status(context.Background(), uid)
		if err != nil {
			t.Fatal(err)
		}
		if st.On && st.Pending == 0 {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("index never finished")
	return semantic.Status{}
}

func shellForm(c client, path string, v url.Values) *http.Response {
	w := c.do(http.MethodPost, path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", true, "HX-Request", "true", "X-Requested-With", "fetch")
	return w.Result()
}

func ndjson(t *testing.T, body string) []map[string]json.RawMessage {
	t.Helper()
	var out []map[string]json.RawMessage
	sc := bufio.NewScanner(strings.NewReader(body))
	for sc.Scan() {
		var m map[string]json.RawMessage
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("line %q: %v", sc.Text(), err)
		}
		out = append(out, m)
	}
	return out
}

func TestSemanticOptInBuildsAndAsks(t *testing.T) {
	e := newSemanticEnv(t)
	owner, friend := e.login(t, "owner@x.com"), e.login(t, "friend@x.com")
	cat, secret := owner.create("Mèo"), owner.create("Lương")
	e.body[cat.ID], e.body[secret.ID] = "Con mèo tên Mướp.", "Bảng lương bí mật."
	if err := e.ps.SetShare(context.Background(), owner.user, cat.ID, "friend@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	page := friend.get("/settings/ai").Body.String()
	if !strings.Contains(page, "Tìm theo ý nghĩa") || !strings.Contains(page, "thêm khoá") {
		t.Fatalf("settings without a key: %s", page)
	}
	if err := e.ai.Store.Save(context.Background(), friend.user.ID, "openai", "sk-friend-key-0000", "", ""); err != nil {
		t.Fatal(err)
	}
	page = friend.get("/settings/ai").Body.String()
	if !strings.Contains(page, "được gửi tới nhà cung cấp") || !strings.Contains(page, "Bật và lập chỉ mục") || !strings.Contains(page, `id="sem-openai"`) {
		t.Fatalf("opt-in note missing: %s", page)
	}
	if r := shellForm(friend, "/settings/semantic", url.Values{"provider": {"openai"}}); r.StatusCode != http.StatusOK {
		t.Fatalf("enable: %d", r.StatusCode)
	}
	st := e.waitBuilt(t, friend.user.ID)
	if st.Pages != 1 {
		t.Fatalf("friend indexed %d pages", st.Pages)
	}
	for _, s := range e.emb.texts {
		if strings.Contains(s, "lương") {
			t.Fatal("a page the friend cannot view was embedded")
		}
	}
	r := postJSON(friend, "/semantic/ask", map[string]string{"q": "Mèo tên gì?"})
	if r.code != http.StatusOK || r.header.Get("Content-Type") != "application/x-ndjson" {
		t.Fatalf("ask: %d %s", r.code, r.body)
	}
	lines := ndjson(t, r.body)
	var srcs []struct {
		N     int    `json:"n"`
		Page  string `json:"page"`
		Title string `json:"title"`
		URL   string `json:"url"`
		Text  string `json:"text"`
	}
	if err := json.Unmarshal(lines[0]["sources"], &srcs); err != nil || len(srcs) != 1 || srcs[0].URL != "/a/"+cat.ID || srcs[0].N != 1 || srcs[0].Text != "" {
		t.Fatalf("sources %s: %v", lines[0]["sources"], err)
	}
	if string(lines[len(lines)-1]["done"]) != "true" || !strings.Contains(r.body, "Mướp") {
		t.Fatalf("answer %s", r.body)
	}
	sr := postJSON(friend, "/semantic/search", map[string]string{"q": "mèo"})
	var res struct {
		Pages []struct{ Title, URL, Snippet string }
	}
	if sr.code != http.StatusOK || json.Unmarshal([]byte(sr.body), &res) != nil || len(res.Pages) != 1 || res.Pages[0].URL != "/a/"+cat.ID {
		t.Fatalf("search: %d %s", sr.code, sr.body)
	}
}

func TestSemanticLostShareNeverAnswers(t *testing.T) {
	e := newSemanticEnv(t)
	owner, friend := e.login(t, "owner@x.com"), e.login(t, "friend@x.com")
	cat := owner.create("Mèo")
	e.body[cat.ID] = "Con mèo tên Mướp."
	ctx := context.Background()
	e.ps.SetShare(ctx, owner.user, cat.ID, "friend@x.com", pages.RoleView)
	e.ai.Store.Save(ctx, friend.user.ID, "openai", "sk-friend-key-0000", "", "")
	if err := e.sem.Enable(ctx, friend.user.ID, "openai", ""); err != nil {
		t.Fatal(err)
	}
	e.waitBuilt(t, friend.user.ID)
	if err := e.ps.RemoveShare(ctx, owner.user, cat.ID, "friend@x.com"); err != nil {
		t.Fatal(err)
	}
	r := postJSON(friend, "/semantic/ask", map[string]string{"q": "mèo"})
	if r.code != http.StatusOK || strings.Contains(r.body, cat.ID) {
		t.Fatalf("ask after unshare: %d %s", r.code, r.body)
	}
	sr := postJSON(friend, "/semantic/search", map[string]string{"q": "mèo"})
	if strings.Contains(sr.body, cat.ID) {
		t.Fatalf("search after unshare: %s", sr.body)
	}
}

func TestSemanticRequestsOnlyFromTheAppShell(t *testing.T) {
	e := newSemanticEnv(t)
	u := e.login(t, "a@x.com")
	ctx := context.Background()
	e.ai.Store.Save(ctx, u.user.ID, "openai", "sk-user-key-00000", "", "")
	for _, path := range []string{"/semantic/ask", "/semantic/search", "/settings/semantic"} {
		for name, hdr := range map[string][]string{
			"no fetch marker": nil,
			"opaque origin":   {"X-Requested-With", "fetch", "Origin", "null"},
			"content origin":  {"X-Requested-With", "fetch", "Origin", testCfg.ContentOrigin},
			"cross-site":      {"X-Requested-With", "fetch", "Sec-Fetch-Site", "cross-site"},
		} {
			w := u.do(http.MethodPost, path, strings.NewReader(`{"q":"mèo"}`), "application/json", true, hdr...)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s: %d", path, name, w.Code)
			}
		}
		if w := u.do(http.MethodPost, path, strings.NewReader(`{"q":"mèo"}`), "application/json", false, "X-Requested-With", "fetch"); w.Code != http.StatusForbidden {
			t.Errorf("%s without csrf: %d", path, w.Code)
		}
	}
	if st, _ := e.sem.Status(ctx, u.user.ID); st.On || e.emb.count() != 0 || len(e.llm.keys) != 0 {
		t.Fatal("a refused request reached the provider or turned the index on")
	}
	if r := postJSON(u, "/semantic/ask", map[string]string{"q": "mèo"}); r.code != http.StatusConflict || !strings.Contains(r.body, "Tìm theo ý nghĩa") {
		t.Fatalf("ask while off: %d %s", r.code, r.body)
	}
}

func TestSemanticOptOutAndKeyDeletion(t *testing.T) {
	e := newSemanticEnv(t)
	u := e.login(t, "a@x.com")
	p := u.create("Mèo")
	e.body[p.ID] = "mèo"
	ctx := context.Background()
	e.ai.Store.Save(ctx, u.user.ID, "openai", "sk-user-key-00000", "", "")
	enable := func() {
		if r := shellForm(u, "/settings/semantic", url.Values{"provider": {"openai"}}); r.StatusCode != http.StatusOK {
			t.Fatalf("enable: %d", r.StatusCode)
		}
		e.waitBuilt(t, u.user.ID)
	}
	chunks := func() int {
		var n int
		e.db.QueryRow(`SELECT count(*) FROM semantic_chunks WHERE user_id = ?`, u.user.ID).Scan(&n)
		return n
	}
	enable()
	for _, action := range []string{"pause", "resume", "cancel"} {
		if r := shellForm(u, "/settings/semantic/"+action, url.Values{}); r.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", action, r.StatusCode)
		}
	}
	if r := shellForm(u, "/settings/semantic/delete", url.Values{}); r.StatusCode != http.StatusOK || chunks() != 0 {
		t.Fatalf("opt-out: %d, %d chunks left", r.StatusCode, chunks())
	}
	enable()
	if chunks() == 0 {
		t.Fatal("rebuild made no chunks")
	}
	if w := u.do(http.MethodPost, "/settings/ai/openai/delete", nil, "", true, "HX-Request", "true"); w.Code != http.StatusOK || chunks() != 0 {
		t.Fatalf("key delete: %d, %d chunks left", w.Code, chunks())
	}
	if st, _ := e.sem.Status(ctx, u.user.ID); st.On {
		t.Fatal("index still on after its key was deleted")
	}
}
