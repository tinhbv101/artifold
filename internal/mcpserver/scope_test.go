package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/db"
)

func (e *env) scopedKey(t *testing.T, email, scope string) string {
	t.Helper()
	u, _ := e.user(t, email)
	key, _, err := e.keys.CreateScoped(context.Background(), u.ID, scope, scope)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func TestMCP_ReadScopeSeesOnlyReadTools(t *testing.T) {
	e := newEnv(t)
	_, full := e.user(t, "full@example.com")
	read := e.scopedKey(t, "read@example.com", apikey.ScopeRead)

	all, err := e.session(t, full).ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	cs := e.session(t, read)
	got, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range got.Tools {
		names = append(names, tool.Name)
		if !readTools[tool.Name] {
			t.Errorf("read key sees write tool %q", tool.Name)
		}
	}
	if len(names) == 0 || len(names) >= len(all.Tools) || !strings.Contains(strings.Join(names, ","), "list") {
		t.Fatalf("read tools = %v (all %d)", names, len(all.Tools))
	}

	var out ListOut
	mustCall(t, cs, "list", ListIn{}, &out)
	if msg := call(t, cs, "publish", PublishIn{Title: "x", Files: site("<p>x</p>")}, nil); !strings.Contains(msg, "read-only") {
		t.Fatalf("publish with read key = %q", msg)
	}
}

func TestMCP_ClipsKeyRefused(t *testing.T) {
	e := newEnv(t)
	clips := e.scopedKey(t, "clips@example.com", apikey.ScopeClips)
	req, _ := http.NewRequest(http.MethodPost, e.srv.URL, strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer "+clips)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", resp.StatusCode)
	}
}

func TestMCP_VerifierAcceptsOnlyFullAndReadKeys(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	keys := apikey.NewService(d, store, time.Now)
	ctx := context.Background()
	if err := store.AddAllowed(ctx, "u@example.com"); err != nil {
		t.Fatal(err)
	}
	u, err := store.UpsertUser(ctx, "u@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	verify := verifier(keys)
	for _, scope := range []string{apikey.ScopeFull, apikey.ScopeRead, apikey.ScopeClips, "", "admin"} {
		key, k, err := keys.Create(ctx, u.ID, "k")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Exec(`UPDATE api_keys SET scope = ? WHERE id = ?`, scope, k.ID); err != nil {
			t.Fatal(err)
		}
		info, err := verify(ctx, key, nil)
		ok := scope == apikey.ScopeFull || scope == apikey.ScopeRead
		if ok != (err == nil) || ok && !slices.Equal(info.Scopes, []string{scope}) {
			t.Errorf("scope %q: info %+v err %v", scope, info, err)
		}
		if !ok && !errors.Is(err, mcpauth.ErrInvalidToken) {
			t.Errorf("scope %q: err %v, want ErrInvalidToken", scope, err)
		}
	}
}
