package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/paths"
)

func TestReadingPathsAPI(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.signIn("a@example.com"), e.signIn("b@example.com"), e.signIn("c@example.com")
	type body = map[string]any
	page := func(who client, title string, with ...string) string {
		t.Helper()
		id := who.createPage(title).ID
		for _, email := range with {
			if w := who.do(http.MethodPut, "/api/v1/pages/"+id+"/shares", body{"email": email, "role": "viewer"}); w.Code >= 300 {
				t.Fatalf("share = %d %s", w.Code, w.Body)
			}
		}
		return id
	}
	open, shut := page(a, "Trang mở", "b@example.com"), page(a, "Trang kín")
	const root = "/api/v1/paths"
	made := decode[paths.JSON](t, a.do(http.MethodPost, root, body{"title": "Người mới", "steps": []body{{"page_id": shut, "note": "ghi chú kín"}, {"page_id": open}}}), http.StatusCreated)
	one := root + "/" + made.ID
	due := time.Now().UTC().AddDate(0, 0, 7).Format(time.DateOnly)
	ask := body{"people": []string{"b@example.com"}, "due": due}
	if got := decode[paths.Assigned](t, a.do(http.MethodPost, one+"/assign", ask), http.StatusOK); got.Done || len(got.Blocked) != 1 || got.Blocked[0].Step != "Trang kín" {
		t.Fatalf("check = %+v", got)
	}
	if got := decode[paths.JSON](t, b.do(http.MethodGet, one, nil), http.StatusOK); got.Assigned {
		t.Fatal("assigned before the author agreed")
	}
	ask["confirm"] = true
	if got := decode[paths.Assigned](t, a.do(http.MethodPost, one+"/assign", ask), http.StatusOK); !got.Done || got.Added != 1 {
		t.Fatalf("assigned = %+v", got)
	}
	mine := decode[paths.JSON](t, b.do(http.MethodGet, one, nil), http.StatusOK)
	if !mine.Assigned || mine.Due != due || mine.Locked != 1 || mine.Total != 1 || len(mine.Steps) != 2 || mine.Steps[0] != (paths.StepJSON{ID: made.Steps[0].ID}) {
		t.Errorf("mine = %+v", mine)
	}
	for _, path := range []string{one, root, "/api/v1/my-work"} {
		if got := b.do(http.MethodGet, path, nil).Body.String(); strings.Contains(got, "kín") || strings.Contains(got, shut) || !strings.Contains(got, made.ID) {
			t.Errorf("%s tells of a closed page, or not of the path: %s", path, got)
		}
	}
	hidden, openStep := one+"/steps/"+made.Steps[0].ID+"/read", one+"/steps/"+made.Steps[1].ID+"/read"
	for _, x := range []struct {
		who          client
		method, path string
		in           any
		want         int
	}{
		{b, http.MethodPut, hidden, nil, http.StatusBadRequest},
		{b, http.MethodPut, openStep, nil, http.StatusNoContent},
		{b, http.MethodPut, one + "/steps/NOPE/read", nil, http.StatusNotFound},
		{c, http.MethodPut, openStep, nil, http.StatusForbidden},
		{c, http.MethodPatch, one, body{"title": "x"}, http.StatusForbidden},
		{c, http.MethodPost, one + "/assign", ask, http.StatusForbidden},
		{c, http.MethodPost, one + "/unassign", body{"email": "b@example.com"}, http.StatusForbidden},
		{c, http.MethodPut, one + "/leads", body{"people": []string{"c@example.com"}}, http.StatusForbidden},
		{c, http.MethodDelete, one, nil, http.StatusForbidden},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodGet, one, nil, http.StatusOK},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodPatch, one, body{"title": "x"}, http.StatusForbidden},
		{a, http.MethodPatch, one, body{"title": "x", "version": 99}, http.StatusBadRequest},
		{a, http.MethodPatch, one, body{"title": "Tuần đầu", "version": 1}, http.StatusOK},
		{a, http.MethodPut, one + "/leads", body{"people": []string{"c@example.com"}}, http.StatusNoContent},
	} {
		if w := x.who.do(x.method, x.path, x.in); w.Code != x.want {
			t.Errorf("%s %s = %d, want %d: %s", x.method, x.path, w.Code, x.want, w.Body)
		}
	}
	got := decode[paths.JSON](t, a.do(http.MethodGet, one, nil), http.StatusOK)
	if got.Title != "Tuần đầu" || len(got.People) != 1 || got.People[0].Done != 1 || len(got.People[0].Blocked) != 1 || len(got.Leads) != 1 {
		t.Errorf("author reads %+v", got)
	}
	if w := e.scopedKey("a@example.com", apikey.ScopeRead).do(http.MethodGet, one, nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), `"people"`) || strings.Contains(w.Body.String(), "b@example.com") {
		t.Errorf("a read-only key reads %d %s", w.Code, w.Body)
	}
	if got := decode[paths.JSON](t, e.scopedKey("a@example.com", apikey.ScopeFull).do(http.MethodGet, one, nil), http.StatusOK); len(got.People) != 1 {
		t.Errorf("a full key reads %+v", got)
	}
	if lead := decode[paths.JSON](t, c.do(http.MethodGet, one, nil), http.StatusOK); len(lead.People) != 1 || lead.People[0].Total != 0 || !lead.CanAssign {
		t.Errorf("in charge reads %+v", lead)
	}
	if other := decode[paths.Listing](t, c.do(http.MethodGet, root, nil), http.StatusOK); len(other.Items) != 1 || other.Partial {
		t.Errorf("list = %+v", other)
	}
	if w := b.do(http.MethodDelete, openStep, nil); w.Code != http.StatusNoContent || decode[paths.JSON](t, b.do(http.MethodGet, one, nil), http.StatusOK).Done != 0 {
		t.Errorf("take back = %d", w.Code)
	}
	if w := a.do(http.MethodPost, one+"/unassign", body{"email": "b@example.com"}); w.Code != http.StatusNoContent {
		t.Errorf("unassign = %d %s", w.Code, w.Body)
	}
	if got := decode[paths.JSON](t, b.do(http.MethodGet, one, nil), http.StatusOK); got.Assigned || got.Author != "" {
		t.Errorf("after = %+v", got)
	}
	if w := a.do(http.MethodDelete, one, nil); w.Code != http.StatusNoContent || a.do(http.MethodGet, one, nil).Code != http.StatusNotFound {
		t.Errorf("delete = %d", w.Code)
	}
}

func TestAWorkspacePathLooksMissingToOthersInTheAPI(t *testing.T) {
	e := newEnv(t)
	a, d, admin := e.signIn("a@example.com"), e.signIn("d@example.com"), e.signIn("admin@example.com")
	type body = map[string]any
	boss, err := e.store.UserByID(context.Background(), admin.id)
	if err != nil {
		t.Fatal(err)
	}
	boss.IsAdmin = true
	made, err := e.ps.CreateWorkspace(context.Background(), boss, "Kín")
	if err == nil {
		err = e.ps.AddWorkspaceMember(context.Background(), boss, made.ID, a.id, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	ws := made.ID
	const root = "/api/v1/paths"
	path := decode[paths.JSON](t, a.do(http.MethodPost, root, body{"title": "Kín", "workspace_id": ws}), http.StatusCreated)
	for _, x := range []struct {
		method, tail string
		in           any
	}{{http.MethodGet, "", nil}, {http.MethodPatch, "", body{"title": "x"}}, {http.MethodDelete, "", nil}, {http.MethodPost, "/assign", body{"people": []string{"d@example.com"}}},
		{http.MethodPost, "/unassign", body{"email": "a@example.com"}}, {http.MethodPut, "/leads", body{"people": []string{}}}, {http.MethodPut, "/steps/x/read", nil}, {http.MethodDelete, "/steps/x/read", nil}} {
		hidden, none := d.do(x.method, root+"/"+path.ID+x.tail, x.in), d.do(x.method, root+"/NOPE"+x.tail, x.in)
		if hidden.Code != http.StatusNotFound || none.Code != hidden.Code || hidden.Body.String() != none.Body.String() {
			t.Errorf("%s %s tells a hidden path (%d %s) from none (%d %s)", x.method, x.tail, hidden.Code, hidden.Body, none.Code, none.Body)
		}
	}
	if got := decode[paths.Listing](t, d.do(http.MethodGet, root, nil), http.StatusOK); got.Items == nil || len(got.Items) != 0 {
		t.Errorf("list = %+v", got)
	}
	if w := d.do(http.MethodPost, root, body{"title": "x", "workspace_id": ws}); w.Code != http.StatusNotFound {
		t.Errorf("a path in a foreign workspace = %d", w.Code)
	}
}
