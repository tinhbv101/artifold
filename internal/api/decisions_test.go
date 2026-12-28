package api

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/live/doc"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func TestDecisionsAPI(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.signIn("a@example.com"), e.signIn("b@example.com"), e.signIn("c@example.com")
	owner, err := e.store.UserByID(t.Context(), a.id)
	if err != nil {
		t.Fatal(err)
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := e.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	page := func(title string) string {
		t.Helper()
		p, err := e.ps.Create(t.Context(), owner, title, templates.Shell(doc.Kind.Name, title, nil))
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE pages SET live_kind = 'doc' WHERE id = ?`, p.ID)
		exec(`INSERT INTO doc_decision_pages(page_id, version) VALUES (?, ?)`, p.ID, p.CurrentVersion)
		return p.ID
	}
	open, secret := page("Mở"), page("Kín")
	if err := e.ps.SetShare(t.Context(), owner, open, "b@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	add := `INSERT INTO doc_decisions(page_id, block_id, text, folded, who, day, status, newer_page, newer_block, changed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`
	exec(add, secret, "s1", "Tăng lương", "tang luong", a.id, "", "decided", "", "")
	exec(add, open, "d1", "Dùng cơ sở dữ liệu", "dung co so du lieu", b.id, "2026-12-28", "replaced", secret, "s1")
	exec(add, open, "d2", "Đề nghị", "de nghi", 0, "", "proposed", open, "d1")
	get := func(who client, query string) doc.DecisionsJSON {
		t.Helper()
		return decode[doc.DecisionsJSON](t, who.do(http.MethodGet, "/api/v1/decisions"+query, nil), http.StatusOK)
	}
	if got := get(a, ""); len(got.Items) != 3 || got.Items[0].ReplacedBy == nil || got.Items[0].ReplacedBy.URL != testCfg.AppOrigin+"/a/"+secret+"#block=s1" || got.Items[0].URL != testCfg.AppOrigin+"/a/"+open+"#block=d1" {
		t.Errorf("the owner reads %+v", got)
	}
	got := get(b, "?q=co%20so")
	if len(got.Items) != 1 || got.Items[0].Day != "2026-12-28" || got.Items[0].DecidedBy == nil || got.Items[0].DecidedBy.ID != b.id || got.Items[0].ReplacedBy != nil {
		t.Errorf("a reader reads %+v", got)
	}
	if raw := b.do(http.MethodGet, "/api/v1/decisions", nil).Body.String(); strings.Contains(raw, secret) || strings.Contains(raw, `"email"`) {
		t.Errorf("a reader is told %s", raw)
	}
	for query, want := range map[string]int{"?status=proposed": 1, "?page_id=" + open: 2, "?page_id=" + secret: 0, "?page_id=nope": 0, fmt.Sprintf("?decided_by=%d", b.id): 1, fmt.Sprintf("?decided_by=%d", a.id): 0, "?limit=1": 1} {
		if got := get(b, query); len(got.Items) != want || got.Items == nil || got.More != (query == "?limit=1") {
			t.Errorf("%s = %+v, want %d", query, got, want)
		}
	}
	if got := get(c, ""); len(got.Items) != 0 || got.More {
		t.Errorf("a stranger reads %+v", got)
	}
	for _, query := range []string{"?status=open", "?limit=0", "?decided_by=an"} {
		if code := b.do(http.MethodGet, "/api/v1/decisions"+query, nil).Code; code != http.StatusUnprocessableEntity && code != http.StatusBadRequest {
			t.Errorf("%s = %d", query, code)
		}
	}
}
