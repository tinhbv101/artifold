package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

type fakeLLM struct {
	mu    sync.Mutex
	keys  []string
	reply string
	err   error
	gate  chan struct{}
}

func (f *fakeLLM) Stream(_ context.Context, key string, _ ai.Request, emit func(string) error) error {
	f.mu.Lock()
	f.keys = append(f.keys, key)
	gate := f.gate
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if f.err != nil {
		return f.err
	}
	for _, w := range strings.SplitAfter(f.reply, " ") {
		if err := emit(w); err != nil {
			return err
		}
	}
	return nil
}

func newAIEnv(t *testing.T, llm *fakeLLM) (testEnv, *ai.Service) {
	e, svc, _ := newAILiveEnv(t, llm)
	return e, svc
}

func newAILiveEnv(t *testing.T, llm *fakeLLM) (testEnv, *ai.Service, *live.Server) {
	t.Helper()
	e := newTestEnv(t)
	sealer, err := notion.NewSealer(testCfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	svc := ai.NewService(ai.NewStore(e.db, sealer, time.Now), ai.Guard{}, func(_ context.Context, id string) (string, string, error) {
		return "Tiêu đề", "Nội dung trang " + id, nil
	}, time.Now)
	svc.NewProvider = func(ai.Cred) (ai.Provider, error) { return llm, nil }
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	liveSrv := live.NewServer(live.NewStore(e.db, time.Now), e.hub, liveAccess{e.ps, e.store}, testCfg.SigningKey, testKinds, time.Now)
	e.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Keys: e.keys, Pages: e.ps, Notify: e.notes, Monitor: e.mon, AI: svc,
		Live: liveSrv, LiveLabels: map[string]string{}})
	return e, svc, liveSrv
}

func postJSON(c client, path string, v any) *httptestResult {
	b, _ := json.Marshal(v)
	w := c.do(http.MethodPost, path, strings.NewReader(string(b)), "application/json", true, "X-Requested-With", "fetch")
	return &httptestResult{w.Code, w.Body.String(), w.Header()}
}

func asciiToast(t *testing.T, h http.Header, want string) {
	t.Helper()
	raw := h.Get("HX-Trigger")
	for i := 0; i < len(raw); i++ {
		if raw[i] >= 0x80 {
			t.Fatalf("HX-Trigger must be ASCII, browsers read headers as Latin-1: %q", raw)
		}
	}
	var m map[string]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil || !strings.Contains(m["ai-toast"], want) {
		t.Fatalf("toast %q: %v", raw, err)
	}
}

type httptestResult struct {
	code   int
	body   string
	header http.Header
}

func TestAISettingsNeverEchoKey(t *testing.T) {
	e, _ := newAIEnv(t, &fakeLLM{})
	u := e.login(t, "a@x.com")
	w := u.do(http.MethodPost, "/settings/ai", strings.NewReader(url.Values{"provider": {"anthropic"}, "key": {"sk-ant-api03-SECRETVALUE9876"}, "model": {"claude-x"}}.Encode()),
		"application/x-www-form-urlencoded", true, "HX-Request", "true")
	if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "SECRETVALUE") || !strings.Contains(w.Body.String(), "…9876") {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	page := u.get("/settings/ai")
	if page.Code != http.StatusOK || strings.Contains(page.Body.String(), "SECRETVALUE") || !strings.Contains(page.Body.String(), "Trợ lý AI") ||
		page.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("settings: %d %s", page.Code, page.Body)
	}
	if w := u.do(http.MethodPost, "/settings/ai", strings.NewReader("provider=custom&key=k-123456789012&model=m&base_url=https://127.0.0.1/v1"),
		"application/x-www-form-urlencoded", true, "HX-Request", "true"); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "nội bộ") {
		t.Fatalf("private custom: %d %s", w.Code, w.Body)
	}
	other := e.login(t, "b@x.com")
	if strings.Contains(other.get("/settings/ai").Body.String(), "…9876") {
		t.Fatal("another user sees the key hint")
	}
	if w := u.do(http.MethodPost, "/settings/ai/anthropic/delete", nil, "", true, "HX-Request", "true"); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "…9876") {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
}

func TestAISettingsTestCall(t *testing.T) {
	llm := &fakeLLM{reply: "OK"}
	e, _ := newAIEnv(t, llm)
	u := e.login(t, "a@x.com")
	u.do(http.MethodPost, "/settings/ai", strings.NewReader("provider=openai&key=sk-proj-abcdefgh1234"), "application/x-www-form-urlencoded", true, "HX-Request", "true")
	w := u.do(http.MethodPost, "/settings/ai/openai/test", nil, "", true, "HX-Request", "true")
	if w.Code != http.StatusOK {
		t.Fatalf("test: %d %v", w.Code, w.Header())
	}
	asciiToast(t, w.Header(), "Khoá hoạt động tốt.")
	llm.err = &ai.Error{Kind: ai.KindKey}
	w = u.do(http.MethodPost, "/settings/ai/openai/test", nil, "", true, "HX-Request", "true")
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Khoá API không hợp lệ") {
		t.Fatalf("bad key test: %d %s", w.Code, w.Body)
	}
	if len(llm.keys) != 2 || llm.keys[0] != "sk-proj-abcdefgh1234" {
		t.Fatalf("keys %v", llm.keys)
	}
}

func TestAIRunAuthzAndStream(t *testing.T) {
	llm := &fakeLLM{reply: "Đây là tóm tắt."}
	e, svc := newAIEnv(t, llm)
	owner, viewer, stranger := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com"), e.login(t, "s@x.com")
	p := owner.create("Trang")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	path := "/a/" + p.ID + "/ai"
	if r := postJSON(viewer, path, ai.Task{Kind: "summary"}); r.code != http.StatusConflict || !strings.Contains(r.body, "chưa thêm khoá") {
		t.Fatalf("no key: %d %s", r.code, r.body)
	}
	ctx := context.Background()
	if err := svc.Store.Save(ctx, owner.user.ID, "openai", "sk-owner-key-0000", "", ""); err != nil {
		t.Fatal(err)
	}
	if r := postJSON(viewer, path, ai.Task{Kind: "summary"}); r.code != http.StatusConflict {
		t.Fatalf("viewer must not use the owner's key: %d %s", r.code, r.body)
	}
	if err := svc.Store.Save(ctx, viewer.user.ID, "gemini", "AIza-viewer-key-1", "", ""); err != nil {
		t.Fatal(err)
	}
	r := postJSON(viewer, path, ai.Task{Kind: "summary"})
	if r.code != http.StatusOK || r.header.Get("Content-Type") != "application/x-ndjson" || r.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("summary: %d %v %s", r.code, r.header, r.body)
	}
	var text strings.Builder
	lines := strings.Split(strings.TrimSpace(r.body), "\n")
	for _, l := range lines[:len(lines)-1] {
		var m struct{ T string }
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("line %q: %v", l, err)
		}
		text.WriteString(m.T)
	}
	if text.String() != "Đây là tóm tắt." || lines[len(lines)-1] != `{"done":true}` {
		t.Fatalf("stream: %q", r.body)
	}
	if llm.keys[len(llm.keys)-1] != "AIza-viewer-key-1" {
		t.Fatalf("keys used: %v", llm.keys)
	}
	if r := postJSON(viewer, path, ai.Task{Kind: "rewrite", Input: "x"}); r.code != http.StatusForbidden {
		t.Fatalf("viewer rewrite: %d", r.code)
	}
	if r := postJSON(stranger, path, ai.Task{Kind: "summary"}); r.code != http.StatusNotFound {
		t.Fatalf("stranger: %d", r.code)
	}
	if r := postJSON(owner, path, ai.Task{Kind: "rewrite", Input: "Đoạn văn"}); r.code != http.StatusOK || llm.keys[len(llm.keys)-1] != "sk-owner-key-0000" {
		t.Fatalf("owner rewrite: %d %v", r.code, llm.keys)
	}
	if r := postJSON(owner, path, ai.Task{Kind: "nope"}); r.code != http.StatusBadRequest {
		t.Fatalf("bad task: %d", r.code)
	}
	w := owner.do(http.MethodPost, path, strings.NewReader(`{"task":"summary"}`), "application/json", false)
	if w.Code != http.StatusForbidden {
		t.Fatalf("no csrf: %d", w.Code)
	}
	llm.err = &ai.Error{Kind: ai.KindQuota}
	if r := postJSON(owner, path, ai.Task{Kind: "summary"}); r.code != http.StatusTooManyRequests || !strings.Contains(r.body, "hạn mức") {
		t.Fatalf("quota: %d %s", r.code, r.body)
	}
}

func TestAIRunMidStreamError(t *testing.T) {
	llm := &fakeLLM{}
	e, svc := newAIEnv(t, llm)
	owner := e.login(t, "owner@x.com")
	p := owner.create("Trang")
	if err := svc.Store.Save(context.Background(), owner.user.ID, "openai", "sk-owner-key-0000", "", ""); err != nil {
		t.Fatal(err)
	}
	svc.NewProvider = func(ai.Cred) (ai.Provider, error) { return midFail{}, nil }
	r := postJSON(owner, "/a/"+p.ID+"/ai", ai.Task{Kind: "summary"})
	if r.code != http.StatusOK || !strings.Contains(r.body, `{"t":"Một "}`) || !strings.Contains(r.body, `"error":"Nhà cung cấp AI không trả lời kịp`) {
		t.Fatalf("%d %s", r.code, r.body)
	}
}

type midFail struct{}

func (midFail) Stream(_ context.Context, _ string, _ ai.Request, emit func(string) error) error {
	if err := emit("Một "); err != nil {
		return err
	}
	return &ai.Error{Kind: ai.KindTimeout}
}

func TestAIStatus(t *testing.T) {
	e, svc := newAIEnv(t, &fakeLLM{})
	u := e.login(t, "a@x.com")
	if b := u.get("/settings/ai/status").Body.String(); !strings.Contains(b, `"on":false`) {
		t.Fatal(b)
	}
	if err := svc.Store.Save(context.Background(), u.user.ID, "openai", "sk-some-key-0000", "", ""); err != nil {
		t.Fatal(err)
	}
	if b := u.get("/settings/ai/status").Body.String(); !strings.Contains(b, `"on":true`) {
		t.Fatal(b)
	}
}

func TestAskInPageComments(t *testing.T) {
	llm := &fakeLLM{reply: "Trang nói về kế hoạch."}
	e, svc := newAIEnv(t, llm)
	owner, viewer := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com")
	p := owner.create("Trang")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := svc.Store.Save(context.Background(), owner.user.ID, "openai", "sk-owner-key-0000", "", ""); err != nil {
		t.Fatal(err)
	}
	hx := func(c client, body string) *httptestResult {
		w := c.do(http.MethodPost, "/a/"+p.ID+"/comments", strings.NewReader(url.Values{"body": {body}}.Encode()), "application/x-www-form-urlencoded", true, "HX-Request", "true")
		return &httptestResult{w.Code, w.Body.String(), w.Header()}
	}
	r := hx(viewer, "@ai trang này nói gì?")
	if r.code != http.StatusOK || strings.Contains(r.body, "kế hoạch") {
		t.Fatalf("viewer without key: %d %v %s", r.code, r.header, r.body)
	}
	asciiToast(t, r.header, "chưa thêm khoá AI")
	if len(llm.keys) != 0 {
		t.Fatal("a key was used for an asker without one")
	}
	llm.mu.Lock()
	gate := make(chan struct{})
	llm.gate = gate
	llm.mu.Unlock()
	r = hx(owner, "@ai trang này nói gì?")
	if r.code != http.StatusOK || !strings.Contains(r.body, ai.Placeholder) || !strings.Contains(r.body, "AI (") {
		t.Fatalf("owner ask must answer at once with a placeholder: %d %s", r.code, r.body)
	}
	close(gate)
	deadline := time.Now().Add(5 * time.Second)
	for {
		list, err := e.ps.ListComments(context.Background(), owner.user, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 3 && list[2].Bot != "" && list[2].Body == "Trang nói về kế hoạch." {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("reply never replaced the placeholder: %+v", list)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if r := hx(owner, "bình thường"); r.code != http.StatusOK || len(llm.keys) != 1 {
		t.Fatalf("plain comment called AI: %v", llm.keys)
	}
}

func TestAIRequestsOnlyFromTheAppShell(t *testing.T) {
	llm := &fakeLLM{reply: "x"}
	e, svc := newAIEnv(t, llm)
	owner := e.login(t, "owner@x.com")
	if err := svc.Store.Save(context.Background(), owner.user.ID, "openai", "sk-owner-key-0000", "", ""); err != nil {
		t.Fatal(err)
	}
	b := owner.createBoard("Bảng")
	for _, path := range []string{"/a/" + b.ID + "/ai", "/a/" + b.ID + "/ai/reply"} {
		for name, hdr := range map[string][]string{
			"no fetch marker": nil,
			"opaque origin":   {"X-Requested-With", "fetch", "Origin", "null"},
			"content origin":  {"X-Requested-With", "fetch", "Origin", testCfg.ContentOrigin},
			"cross-site":      {"X-Requested-With", "fetch", "Sec-Fetch-Site", "cross-site"},
		} {
			w := owner.do(http.MethodPost, path, strings.NewReader(`{"task":"summary"}`), "application/json", true, hdr...)
			if w.Code != http.StatusForbidden {
				t.Errorf("%s %s: %d", path, name, w.Code)
			}
		}
		if w := owner.do(http.MethodPost, path, strings.NewReader(`{"task":"summary"}`), "application/json", false, "X-Requested-With", "fetch"); w.Code != http.StatusForbidden {
			t.Errorf("%s without csrf: %d", path, w.Code)
		}
	}
	if len(llm.keys) != 0 {
		t.Fatal("a refused request reached the provider")
	}
}

func TestAIThreadReplyFromTheAppShell(t *testing.T) {
	llm := &fakeLLM{reply: "Mục tiêu là A."}
	e, svc, ls := newAILiveEnv(t, llm)
	owner, stranger := e.login(t, "owner@x.com"), e.login(t, "s@x.com")
	b := owner.createBoard("Bảng")
	if r := postJSON(owner, "/a/"+b.ID+"/ai/reply", map[string]any{}); r.code != http.StatusConflict {
		t.Fatalf("no key: %d %s", r.code, r.body)
	}
	if err := svc.Store.Save(context.Background(), owner.user.ID, "openai", "sk-owner-key-0000", "", ""); err != nil {
		t.Fatal(err)
	}
	if r := postJSON(stranger, "/a/"+b.ID+"/ai/reply", map[string]any{}); r.code != http.StatusNotFound {
		t.Fatalf("stranger: %d", r.code)
	}
	if r := postJSON(owner, "/a/"+b.ID+"/ai/reply", map[string]any{}); r.code != http.StatusBadRequest {
		t.Fatalf("nothing to answer: %d %s", r.code, r.body)
	}
	ctx := context.Background()
	if _, err := ls.Update(ctx, owner.user.ID, b.ID, "board", live.MaxOps, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "comments", ID: "c1", Data: json.RawMessage(`{"x":1,"y":1,"text":"@ai mục tiêu?"}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if r := postJSON(owner, "/a/"+b.ID+"/ai/reply", map[string]any{}); r.code != http.StatusAccepted {
		t.Fatalf("reply: %d %s", r.code, r.body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		v, err := ls.View(ctx, owner.user.ID, b.ID, "board")
		if err != nil {
			t.Fatal(err)
		}
		done := false
		for _, rec := range v.Records {
			if rec.Coll == "comments" && rec.ID != "c1" && strings.Contains(string(rec.Data), "Mục tiêu là A.") {
				done = true
			}
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the AI reply never landed in the thread")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
