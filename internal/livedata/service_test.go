package livedata

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

func TestOnlyOwnerEditsSources(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, id := e.ownerWithSource(t)
	editor, viewer := e.user(t, "editor@example.com"), e.user(t, "viewer@example.com")
	for email, r := range map[string]pages.Role{"editor@example.com": pages.RoleEdit, "viewer@example.com": pages.RoleView} {
		if err := e.ps.SetShare(ctx, owner, id, email, r); err != nil {
			t.Fatal(err)
		}
	}
	for _, user := range []auth.User{editor, viewer} {
		e.connect(t, user)
		in := SourceInput{Name: "more", Notion: dsB}
		if _, err := e.svc.AddSource(ctx, user, id, in); !errors.Is(err, pages.ErrForbidden) {
			t.Errorf("%s AddSource: %v", user.Email, err)
		}
		if err := e.svc.RemoveSource(ctx, user, id, "tasks"); !errors.Is(err, pages.ErrForbidden) {
			t.Errorf("%s RemoveSource: %v", user.Email, err)
		}
		if _, err := e.svc.SetSources(ctx, user, id, []SourceInput{in}); !errors.Is(err, pages.ErrForbidden) {
			t.Errorf("%s SetSources: %v", user.Email, err)
		}
		srcs, err := e.svc.Sources(ctx, user, id)
		if err != nil || len(srcs) != 1 || srcs[0].Name != "tasks" {
			t.Errorf("%s Sources = %+v, %v", user.Email, srcs, err)
		}
	}
	stranger := e.user(t, "stranger@example.com")
	if _, err := e.svc.Sources(ctx, stranger, id); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("stranger Sources: %v", err)
	}
}

func TestAddSourceValidates(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, id := e.ownerWithSource(t)
	e.fake.denyID(dsBad)
	cases := []struct {
		name string
		in   SourceInput
		want string
	}{
		{"bad name", SourceInput{Name: "Bad Name", Notion: dsB}, "name"},
		{"duplicate", SourceInput{Name: "tasks", Notion: dsB}, "already"},
		{"bad link", SourceInput{Name: "x", Notion: "https://example.com/abc"}, "Notion"},
		{"unreadable database", SourceInput{Name: "x", Notion: dsBad}, "404"},
	}
	for _, c := range cases {
		_, err := e.svc.AddSource(ctx, owner, id, c.in)
		if !errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if err != nil && strings.Contains(err.Error(), testToken) {
			t.Errorf("%s: error leaks the token", c.name)
		}
	}
	for i := 2; i <= 20; i++ {
		e.add(t, owner, id, fmt.Sprintf("s%d", i), dsB)
	}
	if _, err := e.svc.AddSource(ctx, owner, id, SourceInput{Name: "s21", Notion: dsB}); !errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), "20") {
		t.Errorf("21st source: %v", err)
	}

	stranger := e.user(t, "lonely@example.com")
	pid := e.page(t, stranger)
	if _, err := e.svc.AddSource(ctx, stranger, pid, SourceInput{Name: "a", Notion: dsA}); !errors.Is(err, ErrNotConnected) {
		t.Errorf("not connected: %v", err)
	}
}

func TestAddSourceStoresResolvedSource(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.com")
	e.connect(t, owner)
	id := e.page(t, owner)
	dashed := "AAAAAAAA-AAAA-AAAA-AAAA-AAAAAAAAAAAA"
	got, err := e.svc.AddSource(ctx, owner, id, SourceInput{Name: "tasks", Notion: dashed, Properties: []string{" Name ", "", "Points"}})
	if err != nil {
		t.Fatal(err)
	}
	if got.DataSourceID != dsA || got.Title != "Tasks" || strings.Join(got.Properties, ",") != "Name,Points" {
		t.Fatalf("AddSource = %+v", got)
	}
	srcs, err := e.svc.Sources(ctx, owner, id)
	if err != nil || len(srcs) != 1 || srcs[0].DataSourceID != dsA || strings.Join(srcs[0].Properties, ",") != "Name,Points" {
		t.Fatalf("Sources = %+v, %v", srcs, err)
	}
	if err := e.svc.RemoveSource(ctx, owner, id, "tasks"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.RemoveSource(ctx, owner, id, "tasks"); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("second RemoveSource: %v", err)
	}
}

func TestSetSourcesReplaces(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, id := e.ownerWithSource(t)
	e.fake.denyID(dsBad)
	got, err := e.svc.SetSources(ctx, owner, id, []SourceInput{{Name: "a", Notion: dsA}, {Name: "b", Notion: dsB}})
	if err != nil || len(got) != 2 {
		t.Fatalf("SetSources = %+v, %v", got, err)
	}
	bad := [][]SourceInput{
		{{Name: "a", Notion: dsA}, {Name: "a", Notion: dsB}},
		{{Name: "c", Notion: dsBad}},
	}
	for i, in := range bad {
		if _, err := e.svc.SetSources(ctx, owner, id, in); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("bad set %d: %v", i, err)
		}
	}
	srcs, _ := e.svc.Sources(ctx, owner, id)
	if len(srcs) != 2 || srcs[0].Name != "a" || srcs[1].Name != "b" {
		t.Fatalf("a failed set changed the list: %+v", srcs)
	}
	if got, err := e.svc.SetSources(ctx, owner, id, nil); err != nil || len(got) != 0 {
		t.Fatalf("empty set: %+v, %v", got, err)
	}
}

func TestConnectReportsUnreadableSources(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, id := e.ownerWithSource(t)
	e.add(t, owner, id, "people", dsB)

	if _, err := e.svc.Connect(ctx, owner, "wrong-token"); !errors.Is(err, pages.ErrInvalid) || strings.Contains(err.Error(), "wrong-token") {
		t.Fatalf("bad token: %v", err)
	}
	e.fake.denyID(dsB)
	bad, err := e.svc.Connect(ctx, owner, testToken)
	if err != nil {
		t.Fatal(err)
	}
	if len(bad) != 1 || bad[0].Name != "people" {
		t.Fatalf("unreadable = %+v", bad)
	}
	conn, err := e.svc.Connection(ctx, owner)
	if err != nil || !conn.Connected || conn.Unreadable || conn.Workspace != "Acme" {
		t.Fatalf("Connection = %+v, %v", conn, err)
	}

	fresh := e.user(t, "new@example.com")
	if _, err := e.svc.Connect(ctx, fresh, "wrong-token"); !errors.Is(err, pages.ErrInvalid) {
		t.Fatalf("bad token: %v", err)
	}
	if conn, _ := e.svc.Connection(ctx, fresh); conn.Connected {
		t.Fatal("a refused token was stored")
	}
}

// TestTokenNeverLogged drives every logging path, then checks the captured log (TestMain checks again at the end).
func TestTokenNeverLogged(t *testing.T) {
	e := newEnv(t)
	owner, id := e.ownerWithSource(t)
	e.get(id, "tasks")
	e.get(id, "nope")
	e.fake.setQuery(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 500, map[string]string{"code": "x", "message": r.Header.Get("Authorization")})
	})
	e.clock.add(61e9)
	e.get(id, "tasks")
	e.svc.Disconnect(context.Background(), owner)
	e.get(id, "tasks")
	out := logs.String()
	if !strings.Contains(out, "source=tasks") {
		t.Fatalf("expected data request log lines, got %q", out)
	}
	if strings.Contains(out, testToken) {
		t.Fatal("log contains the Notion token")
	}
}

func TestConnectErrorWording(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	u := e.user(t, "owner@example.com")
	e.svc.timeout = 50 * time.Millisecond
	check := func(name, token, want string) {
		t.Helper()
		_, err := e.svc.Connect(ctx, u, token)
		if !errors.Is(err, pages.ErrInvalid) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", name, err, want)
		}
	}
	check("401", "wrong-token", "Notion did not accept this token")
	check("timeout", "secret-slow", "could not reach Notion, try again")
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	e.svc.nc = &notion.Client{BaseURL: closed.URL}
	check("network", testToken, "could not reach Notion, try again")
}
