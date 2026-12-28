package mcpserver

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/agenda"
	"teampages/internal/apikey"
	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/dailyreport"
	"teampages/internal/db"
	"teampages/internal/export"
	"teampages/internal/glossary"
	"teampages/internal/goals"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/livedata"
	"teampages/internal/notify"
	"teampages/internal/notion"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/runtimes"
	"teampages/internal/teamevents"
	"teampages/internal/templates"
	"teampages/internal/timechoice"
	"teampages/internal/timelog"
	"teampages/internal/timeoff"
	"teampages/internal/workload"
)

const appOrigin = "https://app.example"

var pngBytes = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff, 0xfe}

type env struct {
	srv    *httptest.Server
	store  *auth.Store
	keys   *apikey.Service
	pages  *pages.Service
	data   *livedata.Service
	hub    *live.Hub
	live   *live.Store
	cap    *fakeCapture
	notes  *notify.Store
	boards *live.Server
	team   *templates.Team
	db     *sql.DB
}

// liveAccess names users by email, like the app does for users without a name.
type liveAccess struct {
	*pages.Service
	users *auth.Store
}

func (a liveAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Email, err
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	keys := apikey.NewService(d, store, time.Now)
	ps := pages.NewService(d, store, t.TempDir(),
		pages.Limits{MaxFileBytes: 6 << 20, MaxVersionBytes: 6 << 20, MaxFiles: 50}, live.Markers([]live.Kind{live.Board, sheet.Kind, design.Kind, doc.Kind, tasks.Kind, form.Kind, livedb.Kind, dashboard.Kind}), time.Now)
	sealer, err := notion.NewSealer([]byte("test signing key"))
	if err != nil {
		t.Fatal(err)
	}
	data := livedata.NewService(d, ps, &notion.Client{BaseURL: fakeNotion(t)}, sealer, time.Now)
	hub := live.NewHub()
	ls := live.NewStore(d, time.Now)
	boards := live.NewServer(ls, hub, liveAccess{ps, store}, []byte("test signing key"),
		[]live.Kind{live.Board, sheet.Kind, design.Kind, doc.Kind, tasks.Kind, form.Kind, livedb.Kind, dashboard.Kind}, time.Now)
	fc := &fakeCapture{}
	exp := export.New(fc, export.Deps{
		Access: ps.Access,
		Design: func(ctx context.Context, uid int64, id string) ([]live.Record, error) {
			v, err := boards.View(ctx, uid, id, design.Kind.Name)
			return v.Records, err
		},
		Sign: func(context.Context, pages.Page) (string, error) {
			return "http://content.example.test/t/x/index.html", nil
		},
	})
	notes := notify.NewStore(d, time.Now)
	meets := teamevents.New(teamevents.Deps{DB: d, Pages: ps, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: audit.New(d, time.Now).Record, Push: func([]notify.Note) {}})
	team := templates.NewTeam(d, ps, boards, time.Now)
	reading := paths.New(paths.Deps{DB: d, Events: meets, Pages: ps, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: audit.New(d, time.Now).Record, Push: func([]notify.Note) {}})
	work := agenda.New(agenda.Deps{DB: d, Pages: ps, Live: boards, Tasks: doc.NewTaskIndex(d), Notify: notes, Events: meets, Paths: reading, Now: time.Now})
	off := timeoff.New(timeoff.Deps{DB: d, AdminEmail: store.AdminEmail(), Now: time.Now, Notify: notes, Audit: audit.New(d, time.Now).Record, Push: func([]notify.Note) {}})
	aims := goals.New(goals.Deps{DB: d, Pages: ps, Live: boards, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Audit: audit.New(d, time.Now).Record, Push: func([]notify.Note) {}})
	srv := httptest.NewServer(New(keys, ps, data, boards, exp, notes, store, appOrigin, WithPaths(reading), WithTimeOff(off), WithTimeLog(timelog.New(timelog.Deps{DB: d, Live: boards, People: workload.New(d, store, off, time.Now).People, Now: time.Now})), WithGoals(aims), WithDecisions(doc.NewDecisionIndex(d, store.AdminEmail(), boards)), WithTeamTemplates(team), WithAgenda(work), WithGlossary(glossary.New(d, ps, time.Now, audit.New(d, time.Now).Record)), WithEvents(meets),
		WithDailyReports(dailyreport.New(dailyreport.Deps{DB: d, Events: meets, TimeOff: off, Pages: ps, Live: boards, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Push: func([]notify.Note) {}})),
		WithTimeChoices(timechoice.New(timechoice.Deps{DB: d, Events: meets, TimeOff: off, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Push: func([]notify.Note) {}}))))
	t.Cleanup(srv.Close)
	return &env{db: d, srv: srv, store: store, keys: keys, pages: ps, data: data, hub: hub, live: ls, cap: fc, notes: notes, boards: boards, team: team}
}

func (e *env) note(t *testing.T, userID int64, pageID string) {
	t.Helper()
	if _, err := e.notes.Insert(context.Background(), []notify.Note{{UserID: userID, ActorID: userID, Kind: "share", PageID: pageID}}); err != nil {
		t.Fatal(err)
	}
}

// user whitelists a user and returns it with a fresh API key.
func (e *env) user(t *testing.T, email string) (auth.User, string) {
	t.Helper()
	ctx := context.Background()
	if err := e.store.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := e.store.UpsertUser(ctx, email, email, "")
	if err != nil {
		t.Fatal(err)
	}
	key, _, err := e.keys.Create(ctx, u.ID, "test")
	if err != nil {
		t.Fatal(err)
	}
	return u, key
}

type bearer struct{ key string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.key)
	r.Host = "app.example" // production: loopback listener behind a proxy forwarding the public Host
	return http.DefaultTransport.RoundTrip(r)
}

func (e *env) connect(t *testing.T, key string) (*mcp.ClientSession, error) {
	t.Helper()
	c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	cs, err := c.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   e.srv.URL,
		HTTPClient: &http.Client{Transport: bearer{key}},
		MaxRetries: -1,
	}, nil)
	if err == nil {
		t.Cleanup(func() { cs.Close() })
	}
	return cs, err
}

func (e *env) session(t *testing.T, key string) *mcp.ClientSession {
	t.Helper()
	cs, err := e.connect(t, key)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	return cs
}

// call runs a tool; on success it decodes the structured output into out.
func call(t *testing.T, cs *mcp.ClientSession, name string, args, out any) (errText string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	if res.IsError {
		var sb strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				sb.WriteString(tc.Text)
			}
		}
		return sb.String()
	}
	if out != nil {
		b, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("decode %s output: %v", name, err)
		}
	}
	return ""
}

func mustCall(t *testing.T, cs *mcp.ClientSession, name string, args, out any) {
	t.Helper()
	if msg := call(t, cs, name, args, out); msg != "" {
		t.Fatalf("%s: tool error %q", name, msg)
	}
}

func site(body string) []FileIn {
	return []FileIn{{Path: "index.html", Content: body}}
}

func TestMCP_Unauthorized(t *testing.T) {
	e := newEnv(t)
	u, revoked := e.user(t, "a@example.com")
	keys, err := e.keys.List(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.keys.Revoke(context.Background(), u.ID, keys[0].ID); err != nil {
		t.Fatal(err)
	}
	for name, key := range map[string]string{"none": "", "bad": "tp_00000000_" + strings.Repeat("x", 43), "revoked": revoked} {
		t.Run(name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, e.srv.URL, strings.NewReader(`{}`))
			if key != "" {
				req.Header.Set("Authorization", "Bearer "+key)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", resp.StatusCode)
			}
			if _, err := e.connect(t, key); err == nil {
				t.Error("connect succeeded, want failure")
			}
		})
	}
}

func TestMCP_PublishReadList(t *testing.T) {
	e := newEnv(t)
	_, aKey := e.user(t, "a@example.com")
	_, bKey := e.user(t, "b@example.com")
	a, b := e.session(t, aKey), e.session(t, bKey)

	var pub PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Report", Files: []FileIn{
		{Path: "index.html", Content: "<h1>hi</h1>"},
		{Path: "img/logo.png", Content: base64.StdEncoding.EncodeToString(pngBytes), Encoding: "base64"},
	}}, &pub)
	if pub.ID == "" || pub.Version != 1 || pub.URL != appOrigin+"/a/"+pub.ID {
		t.Fatalf("publish = %+v", pub)
	}

	var mine ListOut
	mustCall(t, a, "list", ListIn{}, &mine)
	if len(mine.Pages) != 1 || mine.Pages[0].ID != pub.ID || mine.Pages[0].Role != "owner" ||
		mine.Pages[0].Owner != "a@example.com" || mine.Pages[0].Title != "Report" {
		t.Errorf("owner list = %+v", mine.Pages)
	}
	var other ListOut
	mustCall(t, b, "list", ListIn{}, &other)
	if len(other.Pages) != 0 {
		t.Errorf("new page is visible to another user: %+v", other.Pages)
	}
	if msg := call(t, b, "read", ReadIn{ID: pub.ID}, nil); msg == "" {
		t.Error("another user could read a private page")
	}

	var rd ReadOut
	mustCall(t, a, "read", ReadIn{ID: pub.ID}, &rd)
	got := map[string]FileOut{}
	for _, f := range rd.Files {
		got[f.Path] = f
	}
	if rd.Version != 1 || got["index.html"].Content != "<h1>hi</h1>" || got["index.html"].Binary {
		t.Errorf("index.html = %+v (version %d)", got["index.html"], rd.Version)
	}
	if png := got["img/logo.png"]; !png.Binary || png.Content != "" || png.Size != len(pngBytes) {
		t.Errorf("logo.png = %+v", png)
	}
}

func TestMCP_ListMergesTabs(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, bKey := e.user(t, "b@example.com")
	o, b := e.session(t, oKey), e.session(t, bKey)
	ctx := context.Background()

	var p1, p2 PublishOut
	mustCall(t, o, "publish", PublishIn{Title: "Shared and team", Files: site("1")}, &p1)
	mustCall(t, o, "publish", PublishIn{Title: "Team only", Files: site("2")}, &p2)
	if err := e.pages.SetShare(ctx, owner, p1.ID, "b@example.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{p1.ID, p2.ID} {
		if err := e.pages.SetTeamAccess(ctx, owner, id, pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	var out ListOut
	mustCall(t, b, "list", ListIn{}, &out)
	roles := map[string]string{}
	for _, p := range out.Pages {
		roles[p.ID] = p.Role
	}
	if len(out.Pages) != 2 || roles[p1.ID] != "edit" || roles[p2.ID] != "view" {
		t.Errorf("list = %+v", out.Pages)
	}
	var q ListOut
	mustCall(t, b, "list", ListIn{Query: "team ONLY"}, &q)
	if len(q.Pages) != 1 || q.Pages[0].ID != p2.ID {
		t.Errorf("query list = %+v", q.Pages)
	}
}

func TestMCP_UpdateConflict(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub, upd PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("v1")}, &pub)
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: site("v2")}, &upd)
	if upd.Version != 2 || upd.ID != pub.ID || upd.URL != pub.URL {
		t.Fatalf("update = %+v", upd)
	}
	msg := call(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: site("v3")}, nil)
	if !strings.Contains(msg, "current version is 2") {
		t.Errorf("conflict error = %q", msg)
	}
}

func TestMCP_Permissions(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, vKey := e.user(t, "viewer@example.com")
	_, edKey := e.user(t, "editor@example.com")
	var pub PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "T", Files: site("v1")}, &pub)
	ctx := context.Background()
	if err := e.pages.SetShare(ctx, owner, pub.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.pages.SetShare(ctx, owner, pub.ID, "editor@example.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if msg := call(t, e.session(t, vKey), "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: site("x")}, nil); msg == "" {
		t.Error("viewer update succeeded")
	}
	var upd PublishOut
	mustCall(t, e.session(t, edKey), "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: site("y")}, &upd)
	if upd.Version != 2 {
		t.Errorf("editor update = %+v", upd)
	}
}

func TestMCP_BadInput(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	cases := []struct {
		name  string
		files []FileIn
		want  string
	}{
		{"dotdot path", []FileIn{{Path: "index.html", Content: "x"}, {Path: "../x", Content: "y"}}, "invalid"},
		{"no index", []FileIn{{Path: "about.html", Content: "x"}}, "index.html"},
		{"bad base64", []FileIn{{Path: "index.html", Content: "x"}, {Path: "a.png", Content: "@@not base64", Encoding: "base64"}}, "a.png"},
		{"bad encoding", []FileIn{{Path: "index.html", Content: "x", Encoding: "hex"}}, "encoding"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msg := call(t, cs, "publish", PublishIn{Title: "T", Files: c.files}, nil)
			if !strings.Contains(msg, c.want) {
				t.Errorf("error = %q, want it to contain %q", msg, c.want)
			}
		})
	}
	if msg := call(t, cs, "read", ReadIn{ID: "nope"}, nil); msg != "not found" {
		t.Errorf("read missing = %q", msg)
	}
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "still ok", Files: site("ok")}, &pub)
}

// The SDK's default 4 MiB body cap must not undercut the configured upload limits.
func TestMCP_LargeUploadWithinLimits(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	big := base64.StdEncoding.EncodeToString(make([]byte, 5<<20))
	var pub PublishOut
	mustCall(t, e.session(t, key), "publish", PublishIn{Title: "big", Files: []FileIn{
		{Path: "index.html", Content: "x"}, {Path: "big.bin", Content: big, Encoding: "base64"},
	}}, &pub)
}

const notionToken = "secret-notion-0123456789"

var dsID = strings.Repeat("a", 32)

// fakeNotion answers the Notion endpoints livedata uses and returns its URL.
func fakeNotion(t *testing.T) string {
	t.Helper()
	reply := func(w http.ResponseWriter, status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		json.NewEncoder(w).Encode(v)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/users/me", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"bot": map[string]any{"workspace_name": "Acme"}})
	})
	mux.HandleFunc("GET /v1/data_sources/{id}", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"id": r.PathValue("id"), "title": []any{map[string]any{"plain_text": "Tasks"}}})
	})
	mux.HandleFunc("POST /v1/data_sources/{id}/query", func(w http.ResponseWriter, r *http.Request) {
		reply(w, 200, map[string]any{"results": []any{}, "has_more": false})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv.URL
}

type setIn struct {
	PageID  string `json:"page_id"`
	Sources []any  `json:"sources"`
}

func source(name string) map[string]any {
	return map[string]any{"name": name, "notion": dsID, "properties": []string{"Name"}}
}

// sharedPage publishes a page whose owner has connected Notion and shares it with an editor and a viewer.
func sharedPage(t *testing.T, e *env) (oKey, edKey, vKey, id string) {
	t.Helper()
	owner, oKey := e.user(t, "a@example.com")
	_, edKey = e.user(t, "editor@example.com")
	_, vKey = e.user(t, "viewer@example.com")
	ctx := context.Background()
	if _, err := e.data.Connect(ctx, owner, notionToken); err != nil {
		t.Fatal(err)
	}
	var pub PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	if err := e.pages.SetShare(ctx, owner, pub.ID, "editor@example.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.pages.SetShare(ctx, owner, pub.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	return oKey, edKey, vKey, pub.ID
}

func TestSetDataSources(t *testing.T) {
	e := newEnv(t)
	oKey, edKey, vKey, id := sharedPage(t, e)

	var out SetDataSourcesOut
	mustCall(t, e.session(t, oKey), "set_data_sources", setIn{PageID: id, Sources: []any{source("tasks")}}, &out)
	if len(out.Sources) != 1 || out.Sources[0].Name != "tasks" || out.Sources[0].Title != "Tasks" ||
		out.Sources[0].DataSourceID != dsID || !slices.Equal(out.Sources[0].Properties, []string{"Name"}) {
		t.Errorf("owner set = %+v", out)
	}

	if msg := call(t, e.session(t, edKey), "set_data_sources", setIn{PageID: id, Sources: []any{source("x")}}, nil); !strings.Contains(msg, "forbidden") {
		t.Errorf("editor set = %q, want forbidden", msg)
	}
	if msg := call(t, e.session(t, vKey), "set_data_sources", setIn{PageID: id, Sources: []any{source("x")}}, nil); !strings.Contains(msg, "forbidden") {
		t.Errorf("viewer set = %q, want forbidden", msg)
	}

	msg := call(t, e.session(t, oKey), "set_data_sources", setIn{PageID: id, Sources: []any{source("Bad Name")}}, nil)
	if !strings.Contains(msg, "Bad Name") || !strings.Contains(msg, "lowercase") {
		t.Errorf("bad name = %q, want a readable reason", msg)
	}

	var read ReadOut
	mustCall(t, e.session(t, oKey), "read", ReadIn{ID: id}, &read)
	if !slices.Equal(read.DataSources, []string{"tasks"}) {
		t.Errorf("failed calls changed sources: %v", read.DataSources)
	}
}

func TestReadListsDataSources(t *testing.T) {
	e := newEnv(t)
	oKey, edKey, _, id := sharedPage(t, e)
	var out ReadOut
	mustCall(t, e.session(t, edKey), "read", ReadIn{ID: id}, &out)
	if out.DataSources == nil || len(out.DataSources) != 0 {
		t.Errorf("no sources = %#v, want empty list", out.DataSources)
	}
	mustCall(t, e.session(t, oKey), "set_data_sources", setIn{PageID: id, Sources: []any{source("tasks"), source("people")}}, nil)
	mustCall(t, e.session(t, edKey), "read", ReadIn{ID: id}, &out)
	if !slices.Equal(out.DataSources, []string{"people", "tasks"}) && !slices.Equal(out.DataSources, []string{"tasks", "people"}) {
		t.Errorf("data_sources = %v", out.DataSources)
	}
}

func TestNoTokenInToolResults(t *testing.T) {
	e := newEnv(t)
	oKey, _, _, id := sharedPage(t, e)
	cs := e.session(t, oKey)
	for _, c := range []struct {
		name string
		args any
	}{
		{"set_data_sources", setIn{PageID: id, Sources: []any{source("tasks")}}},
		{"set_data_sources", setIn{PageID: id, Sources: []any{source("Bad Name")}}},
		{"read", ReadIn{ID: id}},
		{"list", ListIn{}},
	} {
		res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: c.name, Arguments: c.args})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		b, _ := json.Marshal(res)
		if strings.Contains(string(b), notionToken) {
			t.Errorf("%s result leaks the Notion token: %s", c.name, b)
		}
	}
}

func TestReadTrashedPage(t *testing.T) {
	e := newEnv(t)
	owner, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("gone")}, &pub)
	if err := e.pages.Delete(context.Background(), owner, pub.ID); err != nil {
		t.Fatal(err)
	}
	for _, v := range []int{0, 1} {
		var out ReadOut
		mustCall(t, cs, "read", ReadIn{ID: pub.ID, Version: v}, &out)
		if len(out.Files) != 1 || out.Files[0].Content != "gone" || out.DataSources == nil || len(out.DataSources) != 0 {
			t.Errorf("version %d: %+v", v, out)
		}
	}
}

func TestPublishDescriptionListsRuntimes(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	res, err := e.session(t, key).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(res.Tools, func(tl *mcp.Tool) bool { return tl.Name == "publish" })
	if i < 0 {
		t.Fatal("no publish tool")
	}
	desc := res.Tools[i].Description
	for _, name := range append(runtimes.Names(), "_rt/") {
		if !strings.Contains(desc, name) {
			t.Errorf("publish description lacks %q", name)
		}
	}
}

func TestPublishDescriptionMentionsWhiteboard(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	res, err := e.session(t, key).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, tl := range res.Tools {
		if tl.Name != "publish" && tl.Name != "update" {
			continue
		}
		seen++
		for _, want := range []string{"board_write", "whiteboard@1.js", "whiteboard@1.css", `<div id="board"></div>`,
			"triangle|hexagon|star|parallelogram|cylinder|cloud|callout", "rotation", "opacity", "strokeWidth", "lineStyle", "bold", "headStart", "locked", "groups"} {
			if !strings.Contains(tl.Description, want) {
				t.Errorf("%s description lacks %q", tl.Name, want)
			}
		}
	}
	if seen != 2 {
		t.Errorf("found %d of publish/update", seen)
	}
}

func TestBoardToolsDescribeDiagrams(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	res, err := e.session(t, key).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"record", "stereotype", "sections", "pk|fk|pkfk", "lanes", "orientation", "lifeline", "activations", "frame", "dividers", "guards",
		"route", "orthogonal|straight|curved", "points", "fromAt", "toAt", "fromRow", "toRow", "fromSide", "labelAt", "msg", "sync|async|return|create",
		"open", "triangle", "diamond-open", "circle-open", "crow-many", "crow-one", "crow-zero-many", "crow-one-many", "crow-zero-one", "bar",
		"flow.terminator", "flow.process", "flow.decision", "flow.data", "flow.document", "flow.multi-document", "flow.predefined", "flow.manual-input",
		"flow.preparation", "flow.delay", "flow.connector", "flow.offpage", "flow.database", "flow.stored-data",
		"bpmn.event-start", "bpmn.event-intermediate", "bpmn.event-end", "bpmn.task", "bpmn.subprocess", "bpmn.gateway-exclusive",
		"bpmn.gateway-parallel", "bpmn.gateway-inclusive", "bpmn.data-object", "bpmn.data-store",
		"uml.actor", "uml.usecase", "uml.component", "uml.package", "uml.note", "uml.interface", "uml.node",
		"arch.server", "arch.database", "arch.queue", "arch.cache", "arch.loadbalancer", "arch.firewall", "arch.user", "arch.mobile",
		"arch.browser", "arch.cloud", "arch.storage", "arch.api", "arch.container", "arch.function", "arch.monitor", "arch.internet",
		"org.card", `Name\nRole`, "mind.topic-central", "mind.topic", "140x100", "80x90",
	}
	seen := 0
	for _, tl := range res.Tools {
		if tl.Name != "board_write" && tl.Name != "publish" {
			continue
		}
		seen++
		for _, w := range want {
			if !strings.Contains(tl.Description, w) {
				t.Errorf("%s description lacks %q", tl.Name, w)
			}
		}
	}
	for _, tl := range res.Tools {
		if tl.Name == "board_read" && !strings.Contains(tl.Description, "board_write") {
			t.Errorf("board_read description does not point at the element formats")
		}
	}
	if seen != 2 {
		t.Errorf("found %d of board_write/publish", seen)
	}
}

func TestMCPBoardReadWrite(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, edKey := e.user(t, "editor@example.com")
	_, vKey := e.user(t, "viewer@example.com")
	ctx := context.Background()
	var pub PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "B", Files: []FileIn{
		{Path: "index.html", Content: `<link rel="stylesheet" href="_rt/whiteboard@1.css"><div id="board"></div><script src="_rt/whiteboard@1.js" defer></script>`},
		{Path: "board.json", Content: `{"meta":{"v":1,"title":"Seed","order":["e1"]},"elements":{"e1":{"type":"text","x":0,"y":0,"text":"Hi"}}}`},
	}}, &pub)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.pages.SetShare(ctx, owner, pub.ID, "editor@example.com", pages.RoleEdit))
	must(e.pages.SetShare(ctx, owner, pub.ID, "viewer@example.com", pages.RoleView))

	// The viewer's first read seeds from board.json.
	vs := e.session(t, vKey)
	var rd BoardReadOut
	mustCall(t, vs, "board_read", BoardReadIn{ID: pub.ID}, &rd)
	if rd.Seq != 1 || rd.Meta["title"] != "Seed" || len(rd.Elements) != 1 || rd.Elements[0]["id"] != "e1" ||
		rd.Elements[0]["text"] != "Hi" || rd.EditorsOnline == nil {
		t.Fatalf("board_read = %+v", rd)
	}
	set := BoardOp{Op: "set", Coll: "elements", ID: "e2", Data: map[string]any{"type": "shape", "kind": "rect", "x": 0, "y": 0, "w": 10, "h": 10}}
	if msg := call(t, vs, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{set}}, nil); !strings.Contains(msg, "forbidden") {
		t.Fatalf("viewer board_write error = %q", msg)
	}

	// An editor's write reaches open streams, attributed to them.
	c := live.NewClient(live.Author{ID: owner.ID, Name: "a@example.com"}, true, false)
	defer e.hub.Subscribe(pub.ID, c)()
	es := e.session(t, edKey)
	var wr BoardWriteOut
	mustCall(t, es, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{set}}, &wr)
	if wr.Seq != 2 {
		t.Fatalf("board_write seq = %d", wr.Seq)
	}
	select {
	case ev := <-c.Events():
		if ev.Name != "batch" || !strings.Contains(string(ev.Data), `"e2"`) || !strings.Contains(string(ev.Data), "editor@example.com") {
			t.Fatalf("event %s %s", ev.Name, ev.Data)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no batch event")
	}
	mustCall(t, es, "board_read", BoardReadIn{ID: pub.ID}, &rd)
	if rd.Seq != 2 || len(rd.Elements) != 2 || !slices.Equal(rd.EditorsOnline, []string{"a@example.com"}) {
		t.Fatalf("board_read after write = %+v", rd)
	}

	// Refusals and conflicts name the ids.
	bad := BoardOp{Op: "set", Coll: "elements", ID: "e3", Data: map[string]any{"type": "text"}}
	if msg := call(t, es, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{bad}}, nil); !strings.Contains(msg, "e3") {
		t.Fatalf("refused error = %q", msg)
	}
	old := int64(1)
	stale := BoardOp{Op: "patch", Coll: "elements", ID: "e2", Fields: map[string]any{"x": 5}, IfSeq: &old}
	if msg := call(t, es, "board_write", BoardWriteIn{ID: pub.ID, Ops: []BoardOp{stale}}, nil); !strings.Contains(msg, "conflict") || !strings.Contains(msg, "e2") {
		t.Fatalf("conflict error = %q", msg)
	}

	// Pages without the whiteboard runtime are not boards.
	var plain PublishOut
	mustCall(t, e.session(t, oKey), "publish", PublishIn{Title: "P", Files: site("x")}, &plain)
	if msg := call(t, e.session(t, oKey), "board_read", BoardReadIn{ID: plain.ID}, nil); msg == "" {
		t.Fatal("board_read on a plain page succeeded")
	}
}

func TestMCP_DeleteMovesPageToTrash(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, edKey := e.user(t, "editor@example.com")
	cs := e.session(t, oKey)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	if err := e.pages.SetShare(context.Background(), owner, pub.ID, "editor@example.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if msg := call(t, e.session(t, edKey), "delete", DeleteIn{ID: pub.ID}, nil); !strings.Contains(msg, "only the page owner") {
		t.Errorf("editor delete = %q, want owner-only refusal", msg)
	}
	var out DeleteOut
	mustCall(t, cs, "delete", DeleteIn{ID: pub.ID}, &out)
	if out.ID != pub.ID || !out.Trashed {
		t.Errorf("delete = %+v", out)
	}
	var list ListOut
	mustCall(t, cs, "list", ListIn{}, &list)
	for _, p := range list.Pages {
		if p.ID == pub.ID {
			t.Error("trashed page still listed")
		}
	}
	p, err := e.pages.Get(context.Background(), owner, pub.ID)
	if err != nil || p.DeletedAt == nil {
		t.Errorf("page not in trash: %+v, %v", p, err)
	}
	if msg := call(t, cs, "delete", DeleteIn{ID: "missing"}, nil); msg != "not found" {
		t.Errorf("unknown id = %q", msg)
	}
}
