package main

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/api"
	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/content"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

const (
	secretWord   = "KHOABIMAT7Q"
	secretNumber = 98123.5
)

func leaks(body string) bool {
	return strings.Contains(strings.ToUpper(body), secretWord) || strings.Contains(body, "98123.5") || strings.Contains(body, "98123,5")
}

type safeBuffer struct {
	sync.Mutex
	b bytes.Buffer
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.Lock()
	defer s.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.Lock()
	defer s.Unlock()
	return s.b.String()
}

func unpacked(b []byte) string {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return string(b)
	}
	var out strings.Builder
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			continue
		}
		data, _ := io.ReadAll(r)
		r.Close()
		out.WriteString(f.Name + "\n" + unpacked(data) + "\n")
	}
	return out.String()
}

type leakEnv struct {
	quizEnv
	gen int64
}

func newLeakEnv(t *testing.T) leakEnv {
	t.Helper()
	e := leakEnv{quizEnv: newQuizEnv(t)}
	_, err := e.app().pages.EnablePublicLink(e.ctx, e.owner, e.page.ID)
	e.ok(err)
	e.gen, err = e.app().pages.PublicLinkGen(e.ctx, e.page.ID)
	e.ok(err)
	e.settings(`{"public":1}`)
	return e
}

func secretKey(right, reveal string, tries int) func(q *form.Quiz) {
	return func(q *form.Quiz) {
		n := secretNumber
		q.Reveal, q.Tries = reveal, tries
		q.Items[0].Right, q.Items[2].Number, q.Items[3].Right = []string{right}, &n, []string{secretWord}
	}
}

func (e leakEnv) serve(r *http.Request) string {
	ctx, cancel := context.WithTimeout(r.Context(), 400*time.Millisecond)
	defer cancel()
	w := httptest.NewRecorder()
	e.app().handler.ServeHTTP(w, r.WithContext(ctx))
	return fmt.Sprintf("%d\n%v\n%s", w.Code, w.Header(), unpacked(w.Body.Bytes()))
}

func (e leakEnv) onContent(path string) string {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.ctx, 300*time.Millisecond)
	defer cancel()
	srv := httptest.NewServer(e.app().handler)
	defer srv.Close()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+path, nil)
	e.ok(err)
	r.Host = contentHost
	res, err := http.DefaultClient.Do(r)
	e.ok(err)
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return fmt.Sprintf("%d\n%s", res.StatusCode, body)
}

func (e leakEnv) signedIn(u auth.User) func(method, path string) string {
	e.t.Helper()
	sess, err := e.app().store.CreateSession(e.ctx, u.ID)
	e.ok(err)
	return func(method, path string) string {
		r := httptest.NewRequest(method, "http://"+appHost+path, nil)
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: sess})
		return e.serve(r)
	}
}

func (e leakEnv) apiKey(u auth.User) string {
	e.t.Helper()
	key, _, err := apikey.NewService(e.db, e.app().store, time.Now).CreateScoped(e.ctx, u.ID, "k", apikey.ScopeRead)
	e.ok(err)
	return key
}

var pathValue = regexp.MustCompile(`\{[^}]+\}`)

func (e leakEnv) fill(path, id string) string {
	return pathValue.ReplaceAllString(strings.Replace(path, "{id}", id, 1), "1")
}

func webPagePaths(t *testing.T) []string {
	t.Helper()
	found := map[string]bool{}
	files, err := filepath.Glob("../../internal/web/*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`"GET (/(?:offline/)?a/\{id\}[^"]*)"`).FindAllSubmatch(src, -1) {
			found[string(m[1])] = !strings.HasSuffix(string(m[1]), ".png") && !strings.HasSuffix(string(m[1]), ".pdf") && !strings.HasSuffix(string(m[1]), "/visual")
		}
	}
	var out []string
	for p, ok := range found {
		if ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	if len(out) < 25 {
		t.Fatalf("found only %d pages", len(out))
	}
	return out
}

func apiPagePaths(t *testing.T) []string {
	t.Helper()
	var spec struct {
		Paths map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(api.Spec, &spec); err != nil {
		t.Fatal(err)
	}
	var out []string
	for p, ops := range spec.Paths {
		if ops["get"] != nil && strings.HasPrefix(p, "/api/v1/pages/{id}") && !strings.Contains(p, "/thumb") {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	if len(out) < 15 {
		t.Fatalf("found only %d routes", len(out))
	}
	return out
}

func (e leakEnv) seenBy(u auth.User, ids ...string) map[string]string {
	e.t.Helper()
	out, get := map[string]string{}, e.signedIn(u)
	key := e.apiKey(u)
	tokens := map[string]string{}
	for _, id := range ids {
		name := map[bool]string{true: "form", false: "sheet"}[id == e.page.ID]
		for _, p := range webPagePaths(e.t) {
			out["web "+name+" "+p] = get(http.MethodGet, e.fill(p, id))
		}
		for _, p := range apiPagePaths(e.t) {
			r := httptest.NewRequest(http.MethodGet, "http://"+appHost+e.fill(p, id), nil)
			r.Header.Set("Authorization", "Bearer "+key)
			out["API "+name+" "+p] = e.serve(r)
		}
		live := content.SignLive(e.formEnv.key, content.LiveToken{PageID: id, UserID: u.ID, Exp: time.Now().Add(time.Hour), Shell: true})
		tokens[name] = live
		for _, rest := range []string{"_live/stream?since=0", "_live/form-result", "_live/refs", "_live/computed", "_live/embeds", "_live/draft/state"} {
			out["live "+name+" "+rest] = e.onContent("/t/" + live + "/" + rest)
		}
		shell := content.Sign(e.formEnv.key, content.Token{PageID: id, Version: 1, Exp: time.Now().Add(time.Hour), UserID: u.ID, Shell: true})
		for _, rest := range []string{"", "index.html", "form.json"} {
			out["content "+name+" /"+rest] = e.onContent("/t/" + shell + "/" + rest)
		}
	}
	for _, p := range []string{"/", "/activity", "/my-work", "/calendar", "/offline/pages", "/approvals"} {
		out["web "+p] = get(http.MethodGet, p)
	}
	for name, text := range e.tools(key, ids) {
		out["MCP "+name] = text
	}
	return out
}

func (e leakEnv) tools(key string, ids []string) map[string]string {
	e.t.Helper()
	srv := httptest.NewServer(e.app().handler)
	defer srv.Close()
	c, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).
		Connect(e.ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: keyTransport(key)}}, nil)
	if err != nil {
		return map[string]string{"connect": err.Error()}
	}
	defer c.Close()
	list, err := c.ListTools(e.ctx, nil)
	e.ok(err)
	calls := map[string]string{}
	for i, id := range ids {
		for _, tool := range list.Tools {
			calls[fmt.Sprint(tool.Name, " ", i)] = fmt.Sprintf(`{"id":%q}`, id)
		}
		for _, what := range []string{"key", "waiting", "done", "mine"} {
			calls[fmt.Sprint("quiz_read ", i, " ", what)] = fmt.Sprintf(`{"id":%q,"what":%q}`, id, what)
		}
	}
	out := map[string]string{}
	for name, args := range calls {
		tool, _, _ := strings.Cut(name, " ")
		res, err := c.CallTool(e.ctx, &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
		if err != nil {
			out[name] = err.Error()
			continue
		}
		b, err := json.Marshal(res)
		e.ok(err)
		out[name] = string(b)
	}
	return out
}

func (e leakEnv) stored() map[string]string {
	e.t.Helper()
	names, err := e.db.Query(`SELECT name FROM sqlite_master WHERE type = 'table' AND name <> 'form_quizzes'`)
	e.ok(err)
	var tables []string
	for names.Next() {
		var n string
		e.ok(names.Scan(&n))
		tables = append(tables, n)
	}
	e.ok(names.Err())
	names.Close()
	out := map[string]string{}
	for _, table := range tables {
		out["table "+table] = e.dump(table)
	}
	return out
}

func (e leakEnv) dump(table string) string {
	rows, err := e.db.Query(`SELECT * FROM "` + table + `"`)
	if err != nil {
		return ""
	}
	defer rows.Close()
	cols, err := rows.Columns()
	e.ok(err)
	var out strings.Builder
	for rows.Next() {
		cells, to := make([]sql.RawBytes, len(cols)), make([]any, len(cols))
		for i := range cells {
			to[i] = &cells[i]
		}
		e.ok(rows.Scan(to...))
		for _, c := range cells {
			out.Write(c)
			out.WriteByte(' ')
		}
	}
	e.ok(rows.Err())
	return out.String()
}

func TestTheAnswerKeyLeavesByNoWay(t *testing.T) {
	logs := &safeBuffer{}
	log.SetOutput(logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	e := newLeakEnv(t)
	a := e.app()
	e.edit(question("l", `{"at":"a5","type":"longtext","label":"Kể thêm"}`))
	longKey := func(change func(*form.Quiz)) func(*form.Quiz) {
		return func(q *form.Quiz) {
			change(q)
			q.Items = append(q.Items, form.QuizItem{ID: "l", Points: 2})
		}
	}
	ctx, cancel := context.WithCancel(e.ctx)
	var running sync.WaitGroup
	for _, run := range []func(context.Context){a.hooks.Run, a.autos.Run, a.search.Run} {
		running.Add(1)
		go func() { defer running.Done(); run(ctx) }()
	}
	stop := sync.OnceFunc(func() { cancel(); running.Wait() })
	t.Cleanup(stop)
	_, err := a.autos.Create(e.ctx, e.owner, automations.Rule{Name: "Báo", PageID: e.page.ID, Trigger: automations.Trigger{Type: events.FormResponse},
		Actions: []automations.Action{{Type: automations.ActNotify, Users: []int64{e.owner.ID}, Text: "{{answer_1}} {{answer_2}} {{answer_3}} {{answer_4}} {{answer_5}} {{score}} {{result}}"}}})
	e.ok(err)
	_, err = e.db.Exec(`INSERT INTO webhooks_out(owner_id, page_id, url, secret, events, created_at) VALUES (?, ?, 'https://example.invalid/hook', x'00', 'form.response', 1)`, e.owner.ID, e.page.ID)
	e.ok(err)

	replies := map[string]string{}
	answer := func(name, tok, body string) {
		_, out := e.post(tok, body, "192.0.2.7")
		b, _ := json.Marshal(out)
		replies[name] = string(b)
	}
	const wrong = `{"answers":{"c":"Vinh","m":["Vàng"],"n":1,"t":"sai","l":"bài làm"}}`
	for _, reveal := range []string{form.RevealPass, form.RevealScore} {
		e.quizEnv.key(longKey(secretKey("Huế", reveal, 0)))
		answer("answer with "+reveal, e.liveTok(e.viewer.ID), wrong)
	}
	answer("a public answer", e.publicTok(e.gen), wrong)
	for name, body := range map[string]string{"no JSON": `{`, "an unknown option": `{"answers":{"c":"Lạ"}}`, "a wrong type": `{"answers":{"n":"x"}}`, "nothing": `{}`} {
		answer(name, e.liveTok(e.viewer.ID), body)
	}
	papers, _, err := a.forms.Papers(e.ctx, e.editor, e.page.ID, false)
	e.ok(err)
	e.ok(a.forms.MarkPaper(e.ctx, e.editor, e.page.ID, papers[0].ID, papers[0].Rev, map[string]int{"l": 1}))
	st := e.quizEnv.key(longKey(secretKey("Vinh", form.RevealScore, 0)))
	_, err = a.forms.MarkAgain(e.ctx, e.editor, e.page.ID, st.Rev)
	e.ok(err)

	team := templates.NewTeam(e.db, a.pages, a.liveSrv, time.Now)
	tt, err := team.Save(e.ctx, e.owner, e.page.ID, "Mẫu bài thi", "", 0)
	e.ok(err)
	made, err := team.Create(e.ctx, e.viewer, fmt.Sprint("team-", tt.ID), "Từ mẫu", nil)
	e.ok(err)
	if got, err := a.forms.Quiz(e.ctx, e.viewer, made.ID); err != nil || got.On || len(got.Items) != 0 {
		t.Errorf("a template carries the key: %+v %v", got, err)
	}
	theirs, err := a.pages.Copy(e.ctx, e.viewer, e.page.ID, pages.CopyInput{Title: "Bản sao"})
	e.ok(err)
	if got, err := a.forms.Quiz(e.ctx, e.viewer, theirs.ID); err != nil || got.On || len(got.Items) != 0 {
		t.Errorf("a viewer's copy carries the key: %+v %v", got, err)
	}

	e.edit(patched("c", `{"options":["Huế","Hà Nội"]}`))
	answer("answer to a stale key", e.liveTok(e.viewer.ID), wrong)
	a.search.Enqueue(e.page.ID)

	ways := map[string]string{}
	add := func(who string, m map[string]string) {
		for k, v := range m {
			ways[who+k] = v
		}
	}
	add("reply: ", replies)
	sheetID := e.form().Sys.Sheet
	e.ok(a.pages.SetShare(e.ctx, e.owner, sheetID, e.viewer.Email, pages.RoleView))
	add("viewer: ", e.seenBy(e.viewer, e.page.ID, sheetID))
	e.ok(a.pages.InviteGuest(e.ctx, e.owner, e.page.ID, "guest@example.net", "view", time.Now().Add(24*time.Hour)))
	guest, err := a.store.UpsertUser(e.ctx, "guest@example.net", "", "")
	e.ok(err)
	add("guest: ", e.seenBy(guest, e.page.ID))
	add("guest who may edit: ", e.seenBy(e.guestEditor(), e.page.ID))
	oldToken := e.liveTok(e.editor.ID)
	e.ok(a.pages.SetShare(e.ctx, e.owner, e.page.ID, e.editor.Email, pages.RoleView))
	add("editor who became a viewer: ", e.seenBy(e.editor, e.page.ID))
	for _, rest := range []string{"_live/stream?since=0", "_live/form-result"} {
		ways["editor who became a viewer: old token "+rest] = e.onContent("/t/" + oldToken + "/" + rest)
	}
	for who, u := range map[string]auth.User{"viewer": e.viewer, "editor who became a viewer": e.editor} {
		full := e.mcp(u)
		for _, what := range []string{"key", "waiting", "done"} {
			ways[who+": MCP with a full key: quiz_read "+what] = full("quiz_read", map[string]any{"id": e.page.ID, "what": what})
		}
		for _, rest := range []string{"/quiz", "/quiz/papers"} {
			code, body := bearerCall(t, a, appHost, "GET", "/api/v1/pages/"+e.page.ID+rest, e.quizEnv.apiKey(u, apikey.ScopeFull), "")
			ways[who+": API with a full key: "+rest] = fmt.Sprint(code, " ", body)
		}
	}
	for _, rest := range []string{"", "index.html", "form.json", "_live/stream?since=0", "_live/form-result", "_live/refs", "_live/guest-comments"} {
		ways["public link /"+rest] = e.onContent("/t/" + e.publicTok(e.gen) + "/" + rest)
	}
	site, err := siteText(a.pages, a.live, a.liveSrv.Kind)(e.ctx, pages.SiteEntry{PageID: e.page.ID, Version: 1, LiveKind: form.Kind.Name})
	e.ok(err)
	ways["site text"] = site
	title, text, _, err := searchRender(a.pages, a.live, a.liveSrv.Kind)(e.ctx, e.page.ID)
	e.ok(err)
	ways["text for search, meaning and AI"] = title + text
	ways["what the owner downloads"] = func() string {
		sess, err := a.store.CreateSession(e.ctx, e.owner.ID)
		e.ok(err)
		w := (user{t, a.handler, e.formEnv.key, sess}).form("/export/pages.zip", url.Values{})
		return unpacked(w.Body.Bytes())
	}()
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(e.dump("notifications"), "bài làm") || !strings.Contains(e.dump("page_search"), "Tên sông"); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the automation or the search index did not run")
		}
	}
	stop()
	add("", e.stored())
	ways["server log"] = logs.String()

	for name, body := range ways {
		if leaks(body) {
			t.Errorf("%s holds the answer key:\n%.600s", name, body)
		}
	}
	for name, want := range map[string]string{
		"viewer: live form _live/stream?since=0": "Tên sông?", "public link /_live/stream?since=0": "Tên sông?", "text for search, meaning and AI": "Tên sông?",
		"viewer: MCP form_read 0": "Tên sông?", "viewer: API sheet /api/v1/pages/{id}": "200", "viewer: MCP sheet_read 1": "Chờ chấm", "viewer: web sheet /a/{id}/export.xlsx": "Chờ chấm",
		"viewer: MCP quiz_read 0 mine": "status", "table notifications": "bài làm", "table page_search": "Tên sông", "table live_records": "Tên sông?",
		"what the owner downloads": "index.html", "guest: live form _live/form-result": "passed", "guest who may edit: live form _live/stream?since=0": "Tên sông?",
		"editor who became a viewer: live form _live/stream?since=0": "Tên sông?", "reply: answer with score": `"on":true`,
	} {
		if body, ok := ways[name]; !ok || !strings.Contains(body, want) {
			t.Errorf("%s proves nothing: %.300s", name, body)
		}
	}
	for _, refused := range []string{"viewer: web form /a/{id}/quiz", "viewer: web form /a/{id}/quiz/papers", "viewer: API form /api/v1/pages/{id}/quiz", "viewer: API form /api/v1/pages/{id}/quiz/papers",
		"guest: web form /a/{id}/quiz", "guest: API form /api/v1/pages/{id}/quiz", "public link /_live/form-result",
		"guest who may edit: web form /a/{id}/quiz", "guest who may edit: web form /a/{id}/quiz/papers", "guest who may edit: API form /api/v1/pages/{id}/quiz",
		"editor who became a viewer: web form /a/{id}/quiz", "viewer: API with a full key: /quiz", "viewer: API with a full key: /quiz/papers",
		"editor who became a viewer: API with a full key: /quiz", "viewer: MCP with a full key: quiz_read key", "viewer: MCP with a full key: quiz_read waiting",
		"viewer: MCP with a full key: quiz_read done", "editor who became a viewer: MCP with a full key: quiz_read key"} {
		if body := ways[refused]; !strings.HasPrefix(body, "403") && !strings.HasPrefix(body, "404") && !strings.HasPrefix(body, "401") && !strings.HasPrefix(body, "error") {
			t.Errorf("%s = %.200s", refused, body)
		}
	}
	if t.Failed() {
		for _, name := range slices.Sorted(maps.Keys(ways)) {
			t.Logf("%s: %.40q", name, ways[name])
		}
	}
	if !leaks(e.dump("form_quizzes")) {
		t.Error("the key is not stored, so the test proves nothing")
	}
}

var passing = regexp.MustCompile(`/t/[^/"\\ ]+|csrf-token" content="[^"]*"|name="once" value="[^"]*"|name=\\?"csrf\\?" value=\\?"[^"]*"|"(?:csrf|token|liveToken|seq|exp|expires|expires_at|client|clientId|now|server_time)\\?":\\?"?[^",}]*|X-CSRF-Token[^}]*|\b\d{10,13}\b|\b\d{4}-\d\d-\d\d[T ]\d\d:\d\d[^" <]*|data-[a-z-]*="[^"]*"|nonce[-=][^' ;>]*|[0-9a-f]{32,}|"id":"p[^"]*"`)

func TestTheRightAnswersShowOnlyInOnesOwnResultAfterTheLastTry(t *testing.T) {
	e := newLeakEnv(t)
	e.settings(`{"public":null}`)
	e.quizEnv.key(secretKey("Huế", form.RevealAnswers, 2))
	const wrong = `{"answers":{"c":"Vinh","m":["Vàng"],"n":1,"t":"sai"}}`
	e.take(e.viewer, wrong)
	for name, body := range e.seenBy(e.viewer, e.page.ID) {
		if leaks(body) {
			t.Errorf("a try is left, and %s holds the answer key: %.300s", name, body)
		}
	}
	e.take(e.viewer, wrong)
	own := []string{"API form /api/v1/pages/{id}/quiz/mine", "MCP quiz_read 0 mine", "live form _live/form-result"}
	for name, body := range e.seenBy(e.viewer, e.page.ID) {
		if leaks(body) != slices.Contains(own, name) {
			t.Errorf("after the last try %s: holds the right answers %v: %.300s", name, leaks(body), body)
		}
	}
	for name, body := range e.seenBy(e.a, e.page.ID) {
		if leaks(body) {
			t.Errorf("for somebody else %s holds the answer key: %.300s", name, body)
		}
	}
	for name, body := range e.stored() {
		if leaks(body) {
			t.Errorf("%s holds the answer key", name)
		}
	}
}

func TestTwoKeysLookTheSameToWhoTakesTheQuiz(t *testing.T) {
	e := newLeakEnv(t)
	var before map[string]string
	var replies [2]string
	for i, right := range []string{"Huế", "Hà Nội"} {
		st := e.quizEnv.key(secretKey(right, form.RevealScore, 0))
		if i == 0 {
			for _, u := range []auth.User{e.viewer, e.b} {
				e.take(u, `{"answers":{"c":"Vinh","m":["Vàng"],"n":1,"t":"sai"}}`)
			}
		} else if st.Changed != 0 {
			t.Fatalf("%d results would change", st.Changed)
		}
		seen := e.seenBy(e.viewer, e.page.ID)
		if i == 0 {
			before = seen
		}
		for name, body := range seen {
			got, want := passing.ReplaceAllString(body, "·"), passing.ReplaceAllString(before[name], "·")
			if got != want {
				at := 0
				for at < len(got) && at < len(want) && got[at] == want[at] {
					at++
				}
				from := max(0, at-80)
				t.Errorf("%s tells the keys apart:\n%.160q\n%.160q", name, want[from:], got[from:])
			}
		}
	}
	for i, right := range []string{"Huế", "Hà Nội"} {
		e.quizEnv.key(secretKey(right, form.RevealScore, 0))
		_, own := e.take(e.a, `{"answers":{"c":"Vinh","m":["Vàng"],"n":1,"t":"sai"}}`)
		b, _ := json.Marshal(own)
		replies[i] = string(b)
	}
	if replies[0] != replies[1] {
		t.Errorf("replies %s and %s", replies[0], replies[1])
	}
}

func TestTheWebhookOfAMarkedAnswerSaysNothingAboutIt(t *testing.T) {
	e := newLeakEnv(t)
	e.quizEnv.key(secretKey("Huế", form.RevealScore, 0))
	bus, got := &events.Bus{}, make(chan events.Event, 1)
	bus.Subscribe(func(ev events.Event) { got <- ev })
	code, _ := formEvents(bus, e.app().forms.Submit)(e.ctx, e.page.ID, live.Submitter{UserID: e.viewer.ID, Shell: true}, map[string]json.RawMessage{"c": json.RawMessage(`"Vinh"`)})
	if code != http.StatusCreated {
		t.Fatalf("submit = %d", code)
	}
	if ev := <-got; ev.Type != events.FormResponse || !maps.Equal(ev.Data, map[string]any{"public": false}) {
		t.Errorf("event = %+v", ev)
	}
}
