package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/notify"
	"teampages/internal/timeoff"
)

func TestTimeOffAPI(t *testing.T) {
	e := newEnv(t)
	admin, a, b := e.signIn(testCfg.AdminEmail), e.signIn("a@example.com"), e.signIn("b@example.com")
	type body = map[string]any
	const path, holidays = "/api/v1/time-off", "/api/v1/holidays"
	made := decode[timeoff.JSON](t, a.do(http.MethodPost, path, body{"from": "2090-01-04", "to": "2090-01-06"}), http.StatusCreated)
	if made.Part != "whole" || made.Email != "a@example.com" || !made.CanEdit || made.From != "2090-01-04" || made.To != "2090-01-06" {
		t.Fatalf("made = %+v", made)
	}
	one := fmt.Sprintf("%s/%d", path, made.ID)
	if got := decode[timeoff.JSON](t, a.do(http.MethodPatch, one, body{"part": "morning"}), http.StatusOK); got.Part != "morning" || got.To != "2090-01-06" {
		t.Errorf("changed = %+v", got)
	}
	if got := decode[timeoff.JSON](t, a.do(http.MethodPatch, one, body{"to": "2090-01-05"}), http.StatusOK); got.Part != "morning" || got.To != "2090-01-05" {
		t.Errorf("the part was lost: %+v", got)
	}
	guest := e.guestOf(a, "guest@example.com")
	day := body{"from": "2090-02-01", "to": "2090-02-01"}
	with := func(k string, v any) body { return body{"from": "2090-02-01", "to": "2090-02-01", k: v} }
	for _, x := range []struct {
		who    client
		method string
		path   string
		in     any
		want   int
	}{
		{b, http.MethodPatch, one, day, http.StatusForbidden},
		{b, http.MethodDelete, one, nil, http.StatusForbidden},
		{b, http.MethodPost, path, with("person", "a@example.com"), http.StatusForbidden},
		{b, http.MethodPost, path, with("part", "x"), http.StatusBadRequest},
		{b, http.MethodPost, path, body{"from": "2090-02-01"}, http.StatusBadRequest},
		{b, http.MethodPost, holidays, with("name", "x"), http.StatusForbidden},
		{b, http.MethodPatch, path + "/999", day, http.StatusNotFound},
		{b, http.MethodPatch, path + "/x", day, http.StatusNotFound},
		{b, http.MethodGet, path + "?from=x", nil, http.StatusBadRequest},
		{admin, http.MethodPost, path, with("person", "nobody@example.com"), http.StatusBadRequest},
		{admin, http.MethodPost, path, with("person", "guest@example.com"), http.StatusBadRequest},
		{admin, http.MethodPost, holidays, with("name", "Lễ"), http.StatusNoContent},
		{admin, http.MethodPatch, one, body{"to": "2090-01-04"}, http.StatusOK},
		{guest, http.MethodGet, path, nil, http.StatusUnauthorized},
		{guest, http.MethodPost, path, day, http.StatusUnauthorized},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodGet, path, nil, http.StatusOK},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodDelete, one, nil, http.StatusForbidden},
	} {
		if w := x.who.do(x.method, x.path, x.in); w.Code != x.want {
			t.Errorf("%s %s = %d, want %d: %s", x.method, x.path, w.Code, x.want, w.Body)
		}
	}
	got := decode[timeoff.Listing](t, b.do(http.MethodGet, path+"?from=2090-01-01&to=2090-12-31", nil), http.StatusOK)
	if len(got.Items) != 1 || got.Items[0].CanEdit || got.Items[0].Part != "morning" || len(got.Holidays) != 1 || got.Holidays[0].Name != "Lễ" || got.Partial {
		t.Fatalf("list = %+v", got)
	}
	if none := decode[timeoff.Listing](t, b.do(http.MethodGet, path+"?person=b@example.com", nil), http.StatusOK); none.Items == nil || len(none.Items) != 0 {
		t.Errorf("one person = %+v", none)
	}
	notes := decode[notesBody](t, a.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK)
	if len(notes.Items) != 1 || notes.Items[0].Kind != notify.KindAutomation || notes.Items[0].Ref != "pName "+testCfg.AdminEmail+" đã sửa ngày vắng của bạn" {
		t.Errorf("notes = %+v", notes.Items)
	}
	hid := fmt.Sprintf("%s/%d", holidays, got.Holidays[0].ID)
	if b, c := b.do(http.MethodDelete, hid, nil), admin.do(http.MethodDelete, hid, nil); b.Code != http.StatusForbidden || c.Code != http.StatusNoContent {
		t.Errorf("delete a holiday = %d %d", b.Code, c.Code)
	}
	if w := a.do(http.MethodDelete, one, nil); w.Code != http.StatusNoContent {
		t.Errorf("delete = %d", w.Code)
	}
}

func TestWorkloadAPIGivesTheLoweredLimitOnlyInItsWeek(t *testing.T) {
	e := newEnv(t)
	a := e.signIn("a@example.com")
	now := time.Now()
	monday := now.AddDate(0, 0, -(int(now.Weekday())+6)%7).Format(time.DateOnly)
	if _, err := e.db.Exec(`INSERT INTO pages(id, title, owner_id, current_version, created_at, updated_at, live_kind) VALUES ('p1', 'Bảng', ?1, 1, 1, 1, 'tasks');
		INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES ('p1', 1, 1, 2, 'tasks');
		INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES ('p1', 'columns', 'c', '{"at":"a0","title":"Cần làm"}', 1, 1, 1),
			('p1', 'cards', 'k', '{"column":"c","at":"a0","title":"Việc","due":"2020-01-01","estimate":2,"assignees":[' || ?1 || ']}', 1, 1, 1)`, a.id); err != nil {
		t.Fatal(err)
	}
	if raw := a.do(http.MethodGet, "/api/v1/workload", nil).Body.String(); strings.Contains(raw, `"limit"`) || !strings.Contains(raw, `"hours"`) {
		t.Errorf("without time off = %s", raw)
	}
	if w := a.do(http.MethodPost, "/api/v1/time-off", map[string]any{"from": monday, "to": monday, "part": "afternoon"}); w.Code != http.StatusCreated {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
	if raw := a.do(http.MethodGet, "/api/v1/workload", nil).Body.String(); strings.Count(raw, `"limit":36`) != 1 || strings.Count(raw, `"limit"`) != 1 {
		t.Errorf("with half a day off = %s", raw)
	}
}
