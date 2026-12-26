package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"teampages/internal/apikey"
	"teampages/internal/glossary"
)

func TestGlossaryAPI(t *testing.T) {
	e := newEnv(t)
	admin, a, b := e.signIn(testCfg.AdminEmail), e.signIn("a@example.com"), e.signIn("b@example.com")
	type body = map[string]any
	type items struct{ Items []glossary.Term }
	made := decode[glossary.Term](t, a.do(http.MethodPost, "/api/v1/glossary", body{"term": "KPI", "spellings": []string{"chỉ tiêu"}, "meaning": "đo kết quả"}), http.StatusCreated)
	if made.Term != "KPI" || !made.CanEdit || len(made.Spellings) != 1 {
		t.Fatalf("made = %+v", made)
	}
	one := "/api/v1/glossary/" + strconv.FormatInt(made.ID, 10)
	if got := decode[items](t, b.do(http.MethodGet, "/api/v1/glossary?q=chi%20tieu", nil), http.StatusOK); len(got.Items) != 1 || got.Items[0].CanEdit {
		t.Errorf("another member reads %+v", got)
	}
	if got := decode[items](t, b.do(http.MethodGet, "/api/v1/glossary?q=zzz", nil), http.StatusOK); got.Items == nil || len(got.Items) != 0 {
		t.Errorf("no match = %+v", got)
	}
	for _, c := range []struct {
		who    client
		method string
		path   string
		in     any
		want   int
	}{
		{b, http.MethodPatch, one, body{"meaning": "x"}, http.StatusForbidden},
		{b, http.MethodDelete, one, nil, http.StatusForbidden},
		{b, http.MethodPost, "/api/v1/glossary", body{"term": "Chỉ Tiêu", "meaning": "x"}, http.StatusBadRequest},
		{b, http.MethodPost, "/api/v1/glossary", body{"term": "kệ", "meaning": "x", "workspace_id": 99}, http.StatusNotFound},
		{a, http.MethodPatch, "/api/v1/glossary/abc", body{}, http.StatusNotFound},
		{a, http.MethodGet, "/api/v1/glossary?workspace_id=x", nil, http.StatusBadRequest},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodGet, "/api/v1/glossary", nil, http.StatusOK},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodPatch, one, body{"meaning": "x"}, http.StatusForbidden},
	} {
		if w := c.who.do(c.method, c.path, c.in); w.Code != c.want {
			t.Errorf("%s %s = %d, want %d: %s", c.method, c.path, w.Code, c.want, w.Body)
		}
	}
	changed := decode[glossary.Term](t, a.do(http.MethodPatch, one, body{"meaning": "mới"}), http.StatusOK)
	if changed.Meaning != "mới" || changed.Term != "KPI" || len(changed.Spellings) != 1 {
		t.Errorf("changed = %+v", changed)
	}
	ctx := context.Background()
	boss, err := e.store.UserByID(ctx, admin.id)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := e.ps.CreateWorkspace(ctx, boss, "Kho")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, boss, ws.ID, a.id, 0); err != nil {
		t.Fatal(err)
	}
	inside := decode[glossary.Term](t, a.do(http.MethodPost, "/api/v1/glossary", body{"term": "kệ", "meaning": "chỗ để hàng", "workspace_id": ws.ID}), http.StatusCreated)
	only := "/api/v1/glossary?workspace_id=" + strconv.FormatInt(ws.ID, 10)
	if got := decode[items](t, a.do(http.MethodGet, only, nil), http.StatusOK); len(got.Items) != 1 || got.Items[0].WorkspaceName != "Kho" {
		t.Errorf("of the workspace = %+v", got)
	}
	for _, out := range []client{b, admin} {
		if w := out.do(http.MethodGet, "/api/v1/glossary", nil); strings.Contains(w.Body.String(), "kệ") {
			t.Error("someone outside the workspace reads its term")
		}
		if w := out.do(http.MethodDelete, "/api/v1/glossary/"+strconv.FormatInt(inside.ID, 10), nil); w.Code != http.StatusNotFound {
			t.Errorf("someone outside deletes its term = %d", w.Code)
		}
	}
	if w := admin.do(http.MethodDelete, one, nil); w.Code != http.StatusNoContent {
		t.Errorf("an administrator deletes = %d", w.Code)
	}
}
