package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/goals"
	"teampages/internal/live/sheet"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func (e *env) secretSheet(host client) string {
	e.t.Helper()
	owner, err := e.store.UserByID(context.Background(), host.id)
	if err != nil {
		e.t.Fatal(err)
	}
	p, err := e.ps.Create(context.Background(), owner, "Lương kín", []pages.File{{Path: "index.html", Data: []byte(`<script src="` + sheet.Kind.Marker + `"></script>`)}, {Path: sheet.Kind.SeedFile, Data: []byte(`[{"set":"B2","input":40}]`)}})
	if err != nil {
		e.t.Fatal(err)
	}
	return p.ID
}

func TestGoalsAPI(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.signIn("a@example.com"), e.signIn("b@example.com"), e.signIn("c@example.com")
	type body = map[string]any
	quarter := time.Now().Format("2006") + "-Q" + string(rune('1'+(int(time.Now().Month())-1)/3))
	result := body{"title": "Doanh thu", "unit": "tr", "target": 100, "value": 20}
	made := decode[goals.JSON](t, a.do(http.MethodPost, "/api/v1/goals", body{"title": "Bán hàng", "owner": "b@example.com", "results": []any{result}}), http.StatusCreated)
	if made.Quarter != quarter || made.OwnerEmail != "b@example.com" || *made.Progress != 20 || !made.CanEdit || made.Closed || len(made.Results) != 1 || !strings.HasSuffix(made.URL, "/goals/"+made.ID) {
		t.Fatalf("made = %+v", made)
	}
	one := "/api/v1/goals/" + made.ID
	kr := one + "/results/" + made.Results[0].ID
	page := e.secretSheet(a)
	src := body{"page_id": page, "cell": "B2"}
	w := a.do(http.MethodPut, kr+"/source", src)
	ask := decode[map[string]string](t, w, http.StatusConflict)
	if !strings.Contains(ask["error"], "Lương kín") || !strings.Contains(ask["error"], "B2") || ask["confirm"] == "" {
		t.Fatalf("asked = %+v", ask)
	}
	src["confirm"] = ask["confirm"]
	bound := decode[goals.JSON](t, a.do(http.MethodPut, kr+"/source", src), http.StatusOK)
	if r := bound.Results[0]; *r.Value != 40 || !r.FromPage || r.Source == nil || r.Source.PageTitle != "Lương kín" || len(r.Points) != 1 {
		t.Fatalf("bound = %+v", r)
	}
	for _, path := range []string{one, "/api/v1/goals", "/api/v1/goals?mine=1"} {
		w := b.do(http.MethodGet, path, nil)
		if raw := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(raw, `"value":40`) || strings.Contains(raw, page) || strings.Contains(raw, "Lương kín") || strings.Contains(raw, `"B2"`) {
			t.Errorf("%s for someone who cannot open the source = %d %s", path, w.Code, raw)
		}
	}
	guest := e.guestOf(a, "guest@example.com")
	read := e.scopedKey("a@example.com", apikey.ScopeRead)
	for _, x := range []struct {
		who    client
		method string
		path   string
		in     any
		want   int
	}{
		{b, http.MethodPut, kr + "/source", body{"page_id": page, "cell": "B2", "confirm": ask["confirm"]}, http.StatusBadRequest},
		{c, http.MethodPut, kr + "/source", src, http.StatusForbidden},
		{c, http.MethodDelete, kr + "/source", nil, http.StatusForbidden},
		{b, http.MethodPatch, kr, body{"value": 1}, http.StatusBadRequest},
		{b, http.MethodPatch, kr, body{"title": "Tên mới", "target": 80}, http.StatusOK},
		{b, http.MethodPatch, kr, body{"target": 0}, http.StatusBadRequest},
		{b, http.MethodPatch, one, body{"title": "Mới"}, http.StatusOK},
		{c, http.MethodPatch, one, body{"title": "x"}, http.StatusForbidden},
		{b, http.MethodPost, one + "/results", body{"title": "Khách", "start": 50, "target": 10, "value": 30}, http.StatusCreated},
		{b, http.MethodPost, one + "/results", body{"title": "Khách"}, http.StatusBadRequest},
		{b, http.MethodPost, one + "/checkins", body{"status": "at_risk", "note": "chậm"}, http.StatusCreated},
		{b, http.MethodPost, one + "/checkins", body{"status": "x"}, http.StatusBadRequest},
		{c, http.MethodPost, one + "/checkins", body{"status": "at_risk"}, http.StatusForbidden},
		{b, http.MethodDelete, kr + "/source", nil, http.StatusOK},
		{b, http.MethodDelete, kr, nil, http.StatusNoContent},
		{b, http.MethodPut, "/api/v1/goals/reminder", body{"on": true}, http.StatusNoContent},
		{read, http.MethodGet, one, nil, http.StatusOK},
		{read, http.MethodPost, one + "/checkins", body{"status": "at_risk"}, http.StatusForbidden},
		{a, http.MethodGet, "/api/v1/goals?quarter=x", nil, http.StatusBadRequest},
		{a, http.MethodGet, "/api/v1/goals?workspace_id=x", nil, http.StatusBadRequest},
		{a, http.MethodPost, "/api/v1/goals", body{"title": "x"}, http.StatusBadRequest},
		{a, http.MethodPost, "/api/v1/goals", body{"title": "x", "owner": "guest@example.com", "results": []any{result}}, http.StatusBadRequest},
	} {
		if w := x.who.do(x.method, x.path, x.in); w.Code != x.want {
			t.Errorf("%s %s = %d, want %d: %s", x.method, x.path, w.Code, x.want, w.Body)
		}
	}
	got := decode[goals.JSON](t, c.do(http.MethodGet, one, nil), http.StatusOK)
	if got.CanEdit || got.Status != "at_risk" || len(got.CheckIns) != 1 || len(got.Results) != 1 || *got.Progress != 50 {
		t.Errorf("read by the team = %+v", got)
	}
	list := decode[goals.ListJSON](t, b.do(http.MethodGet, "/api/v1/goals", nil), http.StatusOK)
	if !list.Reminder || list.Partial || len(list.Items) != 1 || list.Quarter != quarter {
		t.Errorf("list = %+v", list)
	}
	for _, x := range []struct {
		method, path string
		in           any
	}{{http.MethodGet, "/api/v1/goals", nil}, {http.MethodGet, one, nil}, {http.MethodPost, "/api/v1/goals", body{"title": "x", "owner": "a@example.com", "results": []any{result}}}, {http.MethodPut, "/api/v1/goals/reminder", body{"on": true}}} {
		if w := guest.do(x.method, x.path, x.in); w.Code < 400 || strings.Contains(w.Body.String(), "Mới") {
			t.Errorf("a guest: %s %s = %d %s", x.method, x.path, w.Code, w.Body)
		}
	}
	if w := a.do(http.MethodDelete, one, nil); w.Code != http.StatusNoContent {
		t.Errorf("delete = %d %s", w.Code, w.Body)
	}
}

func TestAGoalOfAnotherWorkspaceAnswersLikeNoGoal(t *testing.T) {
	e := newEnv(t)
	a, c := e.signIn("a@example.com"), e.signIn("c@example.com")
	admin := e.signIn("admin@example.com")
	boss, err := e.store.UserByID(context.Background(), admin.id)
	if err != nil {
		t.Fatal(err)
	}
	boss.IsAdmin = true
	ws, err := e.ps.CreateWorkspace(context.Background(), boss, "Kín")
	if err == nil {
		err = e.ps.AddWorkspaceMember(context.Background(), boss, ws.ID, a.id, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	type body = map[string]any
	made := decode[goals.JSON](t, a.do(http.MethodPost, "/api/v1/goals", body{"title": "Kín", "workspace_id": ws.ID, "results": []any{body{"title": "R", "target": 1}}}), http.StatusCreated)
	kr := "/results/" + made.Results[0].ID
	for _, x := range []struct {
		method, tail string
		in           any
	}{{http.MethodGet, "", nil}, {http.MethodPatch, "", body{"owner": "nobody@example.com"}}, {http.MethodDelete, "", nil}, {http.MethodPost, "/results", body{"title": "x"}}, {http.MethodPatch, kr, body{"title": ""}}, {http.MethodDelete, kr, nil},
		{http.MethodPut, kr + "/source", body{"page_id": "x"}}, {http.MethodDelete, kr + "/source", nil}, {http.MethodPost, "/checkins", body{"status": "x"}}} {
		for _, who := range []client{c, admin} {
			hidden, none := who.do(x.method, "/api/v1/goals/"+made.ID+x.tail, x.in), who.do(x.method, "/api/v1/goals/NOPE"+x.tail, x.in)
			if hidden.Code != http.StatusNotFound || hidden.Code != none.Code || hidden.Body.String() != none.Body.String() {
				t.Errorf("%s %s tells a hidden goal (%d %s) from none (%d %s)", x.method, x.tail, hidden.Code, hidden.Body, none.Code, none.Body)
			}
		}
	}
	if w := c.do(http.MethodGet, "/api/v1/goals", nil); strings.Contains(w.Body.String(), "Kín") {
		t.Errorf("listed for others: %s", w.Body)
	}
}

func TestAppsGetAGoalReminderTheyCanShow(t *testing.T) {
	e := newEnv(t)
	a := e.signIn("a@example.com")
	if _, err := e.notes.Insert(context.Background(), []notify.Note{notify.GoalNote(a.id, 2)}); err != nil {
		t.Fatal(err)
	}
	w := a.do(http.MethodGet, "/api/v1/notifications", nil)
	raw := w.Body.String()
	got := decode[notesBody](t, w, http.StatusOK)
	if len(got.Items) != 1 || got.Items[0].Kind != notify.KindAutomation || !strings.HasPrefix(got.Items[0].Ref, "pĐến lúc cập nhật") || strings.Contains(raw, `"goal"`) {
		t.Errorf("notes = %s", raw)
	}
}

func TestAClosedGoalAPI(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.signIn("a@example.com"), e.signIn("b@example.com"), e.signIn("c@example.com")
	type body = map[string]any
	made := decode[goals.JSON](t, a.do(http.MethodPost, "/api/v1/goals", body{"title": "Bán hàng", "owner": "b@example.com", "results": []any{body{"title": "Doanh thu", "target": 100}, body{"title": "Khách", "target": 10, "value": 5}}}), http.StatusCreated)
	one := "/api/v1/goals/" + made.ID
	kr, typed := one+"/results/"+made.Results[0].ID, one+"/results/"+made.Results[1].ID
	page := e.secretSheet(a)
	src := body{"page_id": page, "cell": "B2"}
	ask := decode[map[string]string](t, a.do(http.MethodPut, kr+"/source", src), http.StatusConflict)
	if !strings.Contains(ask["error"], "Trang tính 1") || !strings.Contains(ask["error"], "Khi quý kết thúc") {
		t.Errorf("asked = %s", ask["error"])
	}
	src["confirm"] = ask["confirm"]
	bound := decode[goals.JSON](t, a.do(http.MethodPut, kr+"/source", src), http.StatusOK)
	if got := bound.Results[0].Source.Cell; got != "Trang tính 1!B2" {
		t.Errorf("cell = %q", got)
	}
	if w := a.do(http.MethodPost, one+"/reopen", body{}); w.Code != http.StatusBadRequest {
		t.Errorf("an open goal is opened: %d %s", w.Code, w.Body)
	}
	if _, err := e.db.Exec(`UPDATE goals SET quarter = '2025-Q1'; UPDATE goal_results SET kept = 1 WHERE bound = 1`); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.Delete(context.Background(), mustUser(t, e, a.id), page); err != nil {
		t.Fatal(err)
	}
	w := b.do(http.MethodGet, one, nil)
	got := decode[goals.JSON](t, w, http.StatusOK)
	if r := got.Results[0]; !got.Closed || r.Value == nil || *r.Value != 40 || !r.Kept || r.CanUnbind || r.State != "" || got.CanReopen || strings.Contains(w.Body.String(), "Lương kín") {
		t.Errorf("closed = %s", w.Body)
	}
	for _, x := range []struct {
		who    client
		method string
		path   string
		in     any
		want   int
	}{
		{a, http.MethodDelete, kr + "/source", nil, http.StatusBadRequest},
		{b, http.MethodDelete, kr + "/source", nil, http.StatusBadRequest},
		{b, http.MethodPatch, typed, body{"value": 9}, http.StatusBadRequest},
		{b, http.MethodPost, one + "/reopen", body{}, http.StatusForbidden},
		{c, http.MethodPost, one + "/reopen", body{}, http.StatusForbidden},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodPost, one + "/reopen", body{}, http.StatusForbidden},
		{a, http.MethodPost, one + "/reopen", body{"confirm": src["confirm"]}, http.StatusConflict},
		{a, http.MethodPost, "/api/v1/goals/NOPE/reopen", body{}, http.StatusNotFound},
	} {
		if w := x.who.do(x.method, x.path, x.in); w.Code != x.want {
			t.Errorf("%s %s = %d, want %d: %s", x.method, x.path, w.Code, x.want, w.Body)
		}
	}
	ask = decode[map[string]string](t, a.do(http.MethodPost, one+"/reopen", body{}), http.StatusConflict)
	open := decode[goals.JSON](t, a.do(http.MethodPost, one+"/reopen", body{"confirm": ask["confirm"]}), http.StatusOK)
	if open.Closed || open.ReopenedUntil == "" || !open.CanEdit {
		t.Errorf("opened = %+v", open)
	}
	if w := b.do(http.MethodPatch, typed, body{"value": 9}); w.Code != http.StatusOK {
		t.Errorf("a typed number = %d %s", w.Code, w.Body)
	}
}

func mustUser(t *testing.T, e *env, id int64) auth.User {
	t.Helper()
	u, err := e.store.UserByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}
