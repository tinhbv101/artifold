package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/live/form"
)

func (e quizEnv) mcp(u auth.User) func(tool string, args any) string {
	return e.mcpWith(u, apikey.ScopeFull)
}

func (e quizEnv) mcpWith(u auth.User, scope string) func(tool string, args any) string {
	e.t.Helper()
	key, _, err := apikey.NewService(e.db, e.app().store, time.Now).CreateScoped(e.ctx, u.ID, "k", scope)
	e.ok(err)
	srv := httptest.NewServer(e.app().handler)
	e.t.Cleanup(srv.Close)
	c, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).
		Connect(e.ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: keyTransport(key)}}, nil)
	e.ok(err)
	e.t.Cleanup(func() { c.Close() })
	return func(tool string, args any) string {
		e.t.Helper()
		res, err := c.CallTool(e.ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		e.ok(err)
		b, err := json.Marshal(res.Content)
		e.ok(err)
		if res.IsError {
			return "error " + string(b)
		}
		return strings.ReplaceAll(string(b), `\"`, `"`)
	}
}

func TestQuizTools(t *testing.T) {
	e := newQuizEnv(t)
	id := e.page.ID
	edit, view := e.mcp(e.editor), e.mcp(e.viewer)
	key := func(rev int64) map[string]any {
		return map[string]any{"id": id, "on": true, "pass": 50, "tries": 0, "reveal": "score", "rev": rev,
			"questions": []map[string]any{{"id": "c", "points": 1, "right": []string{"Hà Nội"}}, {"id": "t", "points": 1, "right": []string{"Sông Hồng"}}}}
	}
	for want, got := range map[string]string{
		"forbidden":   view("quiz_write", key(0)),
		"edit access": view("quiz_read", map[string]any{"id": id}),
		"what must":   edit("quiz_read", map[string]any{"id": id, "what": "x"}),
		"either":      edit("quiz_mark", map[string]any{"id": id, "rev": 1}),
	} {
		if !strings.HasPrefix(got, "error") || !strings.Contains(got, want) {
			t.Errorf("%q not in %s", want, got)
		}
	}
	if got := edit("quiz_write", key(0)); !strings.Contains(got, `"rev":1`) {
		t.Fatal(got)
	}
	if got := edit("quiz_write", key(0)); !strings.Contains(got, "conflict") {
		t.Error(got)
	}
	e.edit(question("z", `{"at":"a6","type":"text","label":"Phụ","show":{"if":[{"q":"c","op":"is","v":"Hà Nội"}]}}`))
	e.take(e.viewer, `{"answers":{"c":"Hà Nội","t":"sai"}}`)
	if got := edit("form_write", map[string]any{"id": id, "ops": []any{map[string]any{"update_field": map[string]any{"id": "c", "rename_option": map[string]any{"from": "Hà Nội", "to": "Thủ đô Hà Nội"}}}}}); strings.HasPrefix(got, "error") {
		t.Fatal(got)
	}
	st := e.state()
	if len(st.Stale) != 0 || st.Items[0].Right[0] != "Thủ đô Hà Nội" || st.Fields[len(st.Fields)-1].Show.If[0].V != any("Thủ đô Hà Nội") {
		t.Errorf("after the rename %+v", st)
	}
	if got := edit("form_write", map[string]any{"id": id, "ops": []any{map[string]any{"update_field": map[string]any{"id": "c", "rename_option": map[string]any{"from": "Lạ", "to": "Mới"}}}}}); !strings.HasPrefix(got, "error") {
		t.Error(got)
	}
	e.key(func(q *form.Quiz) {
		q.Items = []form.QuizItem{{ID: "c", Points: 1, Right: []string{"Huế"}}}
	})
	if got := edit("quiz_mark", map[string]any{"id": id, "rev": e.state().Rev, "again": true}); !strings.Contains(got, `"changed":1`) {
		t.Error(got)
	}
	if got := view("quiz_read", map[string]any{"id": id, "what": "mine"}); !strings.Contains(got, `"status":"failed"`) || strings.Contains(got, "Huế") {
		t.Error(got)
	}
}
