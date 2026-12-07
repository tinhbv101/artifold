package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/pages"
)

const appOrigin = "https://app.example"

var pngBytes = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0xff, 0xfe}

type env struct {
	srv   *httptest.Server
	store *auth.Store
	keys  *apikey.Service
	pages *pages.Service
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
		pages.Limits{MaxFileBytes: 6 << 20, MaxVersionBytes: 6 << 20, MaxFiles: 50}, time.Now)
	srv := httptest.NewServer(New(keys, ps, store.UserByID, appOrigin))
	t.Cleanup(srv.Close)
	return &env{srv: srv, store: store, keys: keys, pages: ps}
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
