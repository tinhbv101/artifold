package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/workload"
)

func TestWorkloadAPI(t *testing.T) {
	e := newEnv(t)
	c := e.signIn("a@x.com")
	if _, err := e.db.Exec(`INSERT INTO pages(id, title, owner_id, current_version, created_at, updated_at, live_kind) VALUES ('p1', 'Bảng', ?1, 1, 1, 1, 'tasks')`, c.id); err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES ('p1', 1, 1, 3, 'tasks')`,
		`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES ('p1', 'columns', 'c', '{"at":"a0","title":"Cần làm"}', 1, 1, 1),
			('p1', 'cards', 'k', '{"column":"c","at":"a0","title":"Việc","due":"2020-01-01","estimate":42.25,"assignees":[1]}', 1, 1, 1),
			('p1', 'cards', 'l', '{"column":"c","at":"a1","title":"Lỏng"}', 1, 1, 1)`,
	} {
		if _, err := e.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if spec := c.raw(http.MethodGet, "/api/v1/openapi.json", nil, "").Body.String(); !strings.Contains(spec, "0 does not show that the person is within the limit when board is set or partial is true") {
		t.Error("openapi.json does not say what over leaves out")
	}
	w := c.raw(http.MethodGet, "/api/v1/workload", nil, "")
	var out workloadJSON
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
		t.Fatalf("%d %s %v", w.Code, w.Body, err)
	}
	if len(out.Weeks) != workload.Weeks || out.Weeks[0] != out.CurrentWeek || len(out.People) != 1 || len(out.Unplanned) != 1 {
		t.Fatalf("out = %+v", out)
	}
	p := out.People[0]
	if p.ID != 1 || p.State != "member" || *p.WeeklyHours != 40 || p.Weeks[0] != (workloadWeekJSON{out.CurrentWeek, 42.25, 42.25, 2.25, nil, 0}) {
		t.Errorf("person = %+v", p)
	}
	if u := out.Unplanned[0]; u.CardID != "l" || u.PageID != "p1" || len(u.Missing) != 2 {
		t.Errorf("unplanned = %+v", u)
	}
	if w := e.signIn("b@x.com").raw(http.MethodGet, "/api/v1/workload?board=p1", nil, ""); w.Code != http.StatusNotFound {
		t.Errorf("closed board = %d", w.Code)
	}
}
