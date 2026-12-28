package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/timelog"
	"teampages/internal/workload"
)

func newHoursEnv(t *testing.T) *env {
	t.Helper()
	hours := &timelog.Service{}
	var people *workload.Service
	e := newEnvWith(t, &fakeCapture{}, func(d *Deps) { d.Hours, people = hours, d.Workload })
	srv := live.NewServer(live.NewStore(e.db, time.Now), live.NewHub(), liveAccess{e.ps}, testCfg.SigningKey, []live.Kind{tasks.Kind}, time.Now)
	*hours = *timelog.New(timelog.Deps{DB: e.db, Live: srv, People: people.People, Now: time.Now})
	return e
}

func (e *env) hourBoard(id string, owner client, editors ...client) {
	e.t.Helper()
	if _, err := e.db.Exec(`INSERT INTO pages(id, title, owner_id, current_version, created_at, updated_at, live_kind) VALUES (?1, 'Bảng ' || ?1, ?2, 1, 1, 1, 'tasks');
		INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?1, 1, 1, 2, 'tasks');
		INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?1, 'columns', 'c', '{"at":"a0","title":"Cần làm"}', 1, ?2, 1),
			(?1, 'cards', 'k', '{"column":"c","at":"a0","title":"Việc"}', 1, ?2, 1), (?1, 'cards', 'k2', '{"column":"c","at":"a1","title":"Hai"}', 1, ?2, 1)`, id, owner.id); err != nil {
		e.t.Fatal(err)
	}
	for _, c := range editors {
		if _, err := e.db.Exec(`INSERT INTO page_shares(page_id, email, role) SELECT ?, email, 'edit' FROM users WHERE id = ?`, id, c.id); err != nil {
			e.t.Fatal(err)
		}
	}
}

func TestTimeLogAPI(t *testing.T) {
	e := newHoursEnv(t)
	admin, a, b := e.signIn(testCfg.AdminEmail), e.signIn("a@example.com"), e.signIn("b@example.com")
	e.hourBoard("p1", a, b, admin)
	type body = map[string]any
	const path, clock = "/api/v1/hours", "/api/v1/hours/clock"
	made := decode[timelog.JSON](t, b.do(http.MethodPost, path, body{"page_id": "p1", "card_id": "k", "hours": 1.1, "note": "bí mật"}), http.StatusCreated)
	if made.Hours != 1.1 || made.Day != time.Now().Format(time.DateOnly) || made.CardTitle != "Việc" || !made.Open || made.ID == "" {
		t.Fatalf("made = %+v", made)
	}
	one := path + "/" + made.ID
	if got := decode[timelog.JSON](t, b.do(http.MethodPatch, one, body{"hours": 2, "day": "2026-01-05"}), http.StatusOK); got.Hours != 2 || got.Day != "2026-01-05" || got.Note != "bí mật" {
		t.Errorf("changed = %+v", got)
	}
	guest := e.guestOf(a, "guest@example.com")
	log := body{"page_id": "p1", "card_id": "k", "hours": 1}
	for _, x := range []struct {
		who    client
		method string
		path   string
		in     any
		want   int
	}{
		{a, http.MethodPatch, one, log, http.StatusNotFound},
		{a, http.MethodDelete, one, nil, http.StatusNotFound},
		{admin, http.MethodDelete, one, nil, http.StatusNotFound},
		{admin, http.MethodGet, "/api/v1/pages/p1/hours?week=2026-01-05", nil, http.StatusNotFound},
		{b, http.MethodGet, "/api/v1/pages/p1/hours", nil, http.StatusNotFound},
		{a, http.MethodGet, "/api/v1/pages/none/hours", nil, http.StatusNotFound},
		{b, http.MethodPatch, one, body{"hours": 0}, http.StatusBadRequest},
		{b, http.MethodPost, path, body{"page_id": "p1", "card_id": "k"}, http.StatusBadRequest},
		{b, http.MethodPost, path, body{"page_id": "p1", "card_id": "none", "hours": 1}, http.StatusNotFound},
		{b, http.MethodGet, path + "?week=x", nil, http.StatusBadRequest},
		{guest, http.MethodGet, path, nil, http.StatusUnauthorized},
		{guest, http.MethodPost, path, log, http.StatusUnauthorized},
		{e.scopedKey("b@example.com", apikey.ScopeRead), http.MethodGet, path, nil, http.StatusOK},
		{e.scopedKey("b@example.com", apikey.ScopeRead), http.MethodPost, path, log, http.StatusForbidden},
		{e.scopedKey("b@example.com", apikey.ScopeRead), http.MethodPost, clock, log, http.StatusForbidden},
		{e.scopedKey("b@example.com", apikey.ScopeClips), http.MethodGet, path, nil, http.StatusForbidden},
	} {
		if w := x.who.do(x.method, x.path, x.in); w.Code != x.want {
			t.Errorf("%s %s = %d, want %d: %s", x.method, x.path, w.Code, x.want, w.Body)
		} else if x.who != b && strings.Contains(w.Body.String(), "bí mật") {
			t.Errorf("%s %s leaks: %s", x.method, x.path, w.Body)
		}
	}
	report := decode[timelog.ReportJSON](t, a.do(http.MethodGet, "/api/v1/pages/p1/hours?week=2026-01-07", nil), http.StatusOK)
	if report.Week != "2026-01-05" || report.Total != 2 || len(report.People) != 1 || report.People[0].Name != "Name b@example.com" || report.People[0].Entries[0].ID != "" {
		t.Errorf("report = %+v", report)
	}
	if none := decode[timelog.WeekJSON](t, a.do(http.MethodGet, path+"?week=2026-01-05", nil), http.StatusOK); none.Entries == nil || len(none.Entries) != 0 || none.Total != 0 || none.Clock != nil {
		t.Errorf("the owner's own week = %+v", none)
	}

	started := decode[timelog.ClockJSON](t, b.do(http.MethodPost, clock, body{"page_id": "p1", "card_id": "k"}), http.StatusOK)
	if again := decode[timelog.ClockJSON](t, b.do(http.MethodPost, clock, body{"page_id": "p1", "card_id": "k"}), http.StatusOK); again.ID != started.ID || !again.NeedsHours {
		t.Errorf("started twice = %+v %+v", started, again)
	}
	if w := b.do(http.MethodPost, clock, body{"page_id": "p1", "card_id": "k2"}); w.Code != http.StatusBadRequest {
		t.Errorf("a second clock = %d", w.Code)
	}
	if got := decode[timelog.WeekJSON](t, b.do(http.MethodGet, path, nil), http.StatusOK); got.Clock == nil || got.Clock.ID != started.ID {
		t.Errorf("the clock is not shown: %+v", got)
	}
	if raw := a.do(http.MethodGet, "/api/v1/pages/p1/hours", nil).Body.String() + a.do(http.MethodGet, path, nil).Body.String(); strings.Contains(raw, "clock") || strings.Contains(raw, "started") {
		t.Errorf("the owner learns of the clock: %s", raw)
	}
	for _, in := range []body{{"id": started.ID}, {"id": started.ID, "hours": 0}} {
		if w := b.do(http.MethodPost, clock+"/stop", in); w.Code != http.StatusBadRequest {
			t.Errorf("stop %v = %d %s", in, w.Code, w.Body)
		}
	}
	if got := decode[timelog.JSON](t, b.do(http.MethodPost, clock+"/stop", body{"id": started.ID, "hours": 0.5}), http.StatusOK); got.Hours != 0.5 || got.ID != started.ID {
		t.Errorf("stopped = %+v", got)
	}
	if got := decode[struct {
		Error string
		Entry timelog.JSON
	}](t, b.do(http.MethodPost, clock+"/stop", body{"id": started.ID, "hours": 3}), http.StatusConflict); got.Error == "" || got.Entry.ID != started.ID || got.Entry.Hours != 0.5 {
		t.Errorf("stopped again with other hours = %+v", got)
	}
	if w := b.do(http.MethodPost, path, body{"page_id": "p1", "card_id": "k", "hours": 24}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "24") {
		t.Errorf("over 24 hours in a day = %d %s", w.Code, w.Body)
	}
	if w := b.do(http.MethodDelete, clock+"?id="+started.ID, nil); w.Code != http.StatusBadRequest {
		t.Errorf("throwing away a stopped clock = %d", w.Code)
	}
	if w := b.do(http.MethodDelete, one, nil); w.Code != http.StatusNoContent {
		t.Errorf("delete = %d", w.Code)
	}
}

func TestTheAPIKeepsPastHoursFromAnAdministratorWhoTakesTheBoard(t *testing.T) {
	e := newHoursEnv(t)
	admin, a, b := e.signIn(testCfg.AdminEmail), e.signIn("a@example.com"), e.signIn("b@example.com")
	e.hourBoard("p1", a, b)
	log := func(hours float64) {
		t.Helper()
		if w := b.do(http.MethodPost, "/api/v1/hours", map[string]any{"page_id": "p1", "card_id": "k", "hours": hours, "note": "bí mật"}); w.Code != http.StatusCreated {
			t.Fatalf("add = %d %s", w.Code, w.Body)
		}
	}
	log(3)
	ctx, boss := context.Background(), auth.User{ID: admin.id, Email: testCfg.AdminEmail, IsAdmin: true}
	req := pages.HandoverRequest{From: a.id, To: testCfg.AdminEmail, Keep: pages.RoleEdit}
	plan, err := e.ps.PlanHandover(ctx, boss, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Confirm = plan.Hash
	if _, err := e.ps.HandOver(ctx, boss, req); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/v1/pages/p1/hours", "/api/v1/workload"} {
		if w := admin.do(http.MethodGet, path, nil); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "bí mật") || strings.Contains(w.Body.String(), `"logged"`) {
			t.Errorf("%s = %d %s", path, w.Code, w.Body)
		}
	}
	log(0.5)
	if got := decode[timelog.ReportJSON](t, admin.do(http.MethodGet, "/api/v1/pages/p1/hours", nil), http.StatusOK); got.Total != 0.5 {
		t.Errorf("hours written afterwards = %+v", got)
	}
}

func TestWorkloadAPIGivesLoggedHoursOnlyToWhoMayKnow(t *testing.T) {
	e := newHoursEnv(t)
	a, b, c := e.signIn("a@example.com"), e.signIn("b@example.com"), e.signIn("c@example.com")
	e.hourBoard("p1", a, b, c)
	if _, err := e.db.Exec(`UPDATE live_records SET data = '{"column":"c","at":"a0","title":"Việc","due":"2020-01-01","estimate":2,"assignees":[' || ? || ']}' WHERE id = 'k'`, b.id); err != nil {
		t.Fatal(err)
	}
	before := c.do(http.MethodGet, "/api/v1/workload", nil).Body.String()
	if w := b.do(http.MethodPost, "/api/v1/hours", map[string]any{"page_id": "p1", "card_id": "k", "hours": 1.25}); w.Code != http.StatusCreated {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
	for _, x := range []struct {
		who  client
		want int
	}{{a, 1}, {b, 1}, {c, 0}} {
		if raw := x.who.do(http.MethodGet, "/api/v1/workload", nil).Body.String(); strings.Count(raw, `"logged":1.25`) != x.want || strings.Count(raw, `"logged"`) != x.want {
			t.Errorf("%s", fmt.Sprint(x.who.id, raw))
		}
	}
	if after := c.do(http.MethodGet, "/api/v1/workload", nil).Body.String(); after != before {
		t.Errorf("someone else notices:\n%s\n%s", before, after)
	}
}
