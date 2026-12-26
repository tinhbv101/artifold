package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"teampages/internal/agenda"
	"teampages/internal/apikey"
	"teampages/internal/pages"
)

func TestMyWorkAPIIsTheCallersOwn(t *testing.T) {
	e := newEnv(t)
	a, b := e.signIn("a@x.com"), e.signIn("b@x.com")
	for _, q := range []string{
		`INSERT INTO pages(id, title, owner_id, current_version, created_at, updated_at, live_kind) VALUES ('p1', 'Bảng', ?1, 1, 1, 1, 'tasks')`,
		`INSERT INTO live_stores(page_id, seq, bytes, records, kind) SELECT 'p1', 1, 1, 3, 'tasks' WHERE ?1`,
		`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES ('p1', 'columns', 'c', '{"at":"a0","title":"Cần làm"}', 1, 1, 1),
			('p1', 'columns', 'd', '{"at":"a1","title":"Xong"}', 1, 1, 1), ('p1', 'cards', 'k', json_object('column', 'c', 'at', 'a0', 'title', 'Việc', 'due', '2020-01-01', 'assignees', json_array(?1)), 1, 1, 1)`,
	} {
		if _, err := e.db.Exec(q, a.id); err != nil {
			t.Fatal(err)
		}
	}
	read := func(c client, query string) agenda.Work {
		t.Helper()
		w := c.raw(http.MethodGet, "/api/v1/my-work"+query, nil, "")
		var out agenda.Work
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK {
			t.Fatalf("%d %s %v", w.Code, w.Body, err)
		}
		return out
	}
	out := read(a, "?timezone=Asia/Tokyo&kind=card")
	want := agenda.WorkItem{Kind: "card", Group: "overdue", Title: "Việc", PageID: "p1", PageTitle: "Bảng", ID: "k", Day: "2020-01-01", CanFinish: true, URL: testCfg.AppOrigin + "/a/p1#card=k"}
	if out.Timezone != "Asia/Tokyo" || len(out.Today) != 10 || len(out.Items) != 1 || out.Items[0] != want {
		t.Errorf("out = %+v", out)
	}
	if out := read(b, ""); len(out.Items) != 0 || out.Timezone == "" || out.Timezone == "Local" {
		t.Errorf("another person = %+v", out)
	}
	for _, bad := range []string{"?timezone=Nowhere/Land", "?timezone=Local", "?kind=row"} {
		if w := a.raw(http.MethodGet, "/api/v1/my-work"+bad, nil, ""); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d", bad, w.Code)
		}
	}
}

func TestPagesToConfirmStayOutOfAKeysWork(t *testing.T) {
	e := newEnv(t)
	owner, reader := e.signIn("a@x.com"), e.scopedKey("b@x.com", apikey.ScopeRead)
	session := e.signIn("b@x.com")
	u, err := e.store.UserByID(context.Background(), owner.id)
	if err != nil {
		t.Fatal(err)
	}
	created, err := e.ps.Create(context.Background(), u, "Quy trình", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	p := created.ID
	if err := e.ps.SetShare(context.Background(), u, p, "b@x.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.AskRead(context.Background(), u, p, pages.ReadAsk{Emails: []string{"b@x.com"}}); err != nil {
		t.Fatal(err)
	}
	if out := decode[agenda.Work](t, session.do(http.MethodGet, "/api/v1/my-work", nil), http.StatusOK); len(out.Items) != 1 || out.Items[0].Kind != agenda.KindRead {
		t.Errorf("a session = %+v", out.Items)
	}
	if out := decode[agenda.Work](t, reader.do(http.MethodGet, "/api/v1/my-work", nil), http.StatusOK); len(out.Items) != 0 {
		t.Errorf("a key = %+v", out.Items)
	}
	if w := reader.do(http.MethodGet, "/api/v1/my-work?kind=read", nil); w.Code != http.StatusBadRequest {
		t.Errorf("a key asks for them = %d", w.Code)
	}
}
