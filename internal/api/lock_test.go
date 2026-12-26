package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestLockingAPage(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, an := e.signIn("owner@example.com"), e.signIn("an@example.com")
	me, err := e.store.UserByID(ctx, owner.id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.ps.Create(ctx, me, "Quy trình", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.Create(ctx, me, "Khác", []pages.File{{Path: "index.html", Data: []byte("x")}}); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, me, p.ID, "an@example.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/pages/" + p.ID
	for _, tc := range []struct {
		name, method, path string
		who                client
		body               any
		code               int
		has, lacks         string
	}{
		{"an editor may not", http.MethodPut, "/lock", an, nil, http.StatusForbidden, "", ""},
		{"nor open it to editors", http.MethodPut, "/editors-lock", an, map[string]any{"on": true}, http.StatusForbidden, "", ""},
		{"the owner opens it to editors", http.MethodPut, "/editors-lock", owner, map[string]any{"on": true}, http.StatusOK, `"editors_lock":true`, "locked_at"},
		{"an editor sees it", http.MethodGet, "", an, nil, http.StatusOK, `"can_lock":true`, "can_unlock"},
		{"the owner locks", http.MethodPut, "/lock", owner, nil, http.StatusOK, `"can_unlock":true`, "can_lock"},
		{"an editor sees who", http.MethodGet, "", an, nil, http.StatusOK, `"locked_by":"`, "can_unlock"},
		{"a rename is refused", http.MethodPatch, "", owner, map[string]any{"title": "Mới"}, http.StatusConflict, "đã chốt", ""},
		{"an editor may not unlock it", http.MethodDelete, "/lock", an, nil, http.StatusForbidden, "", ""},
		{"the owner unlocks", http.MethodDelete, "/lock", owner, nil, http.StatusOK, `"can_lock":true`, "locked_at"},
		{"an editor locks", http.MethodPut, "/lock", an, nil, http.StatusOK, `"can_unlock":true`, ""},
	} {
		w := tc.who.do(tc.method, path+tc.path, tc.body)
		body := w.Body.String()
		if w.Code != tc.code || !strings.Contains(body, tc.has) || tc.lacks != "" && strings.Contains(body, tc.lacks) {
			t.Errorf("%s: %d %s", tc.name, w.Code, body)
		}
	}
	if body := owner.do(http.MethodGet, "/api/v1/pages?locked=1", nil).Body.String(); !strings.Contains(body, "Quy trình") || strings.Contains(body, "Khác") {
		t.Errorf("filtered = %s", body)
	}
	if w := owner.do(http.MethodGet, "/api/v1/pages?locked=maybe", nil); w.Code != http.StatusBadRequest {
		t.Errorf("a bad value = %d", w.Code)
	}
}

func TestSwitchingTheLockTooOftenAnswers429(t *testing.T) {
	e := newEnv(t)
	owner := e.signIn("owner@example.com")
	me, err := e.store.UserByID(context.Background(), owner.id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.ps.Create(context.Background(), me, "Quy trình", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	code, body := http.StatusOK, ""
	for n := 0; n < 40 && code == http.StatusOK; n++ {
		w := owner.do([]string{http.MethodPut, http.MethodDelete}[n%2], "/api/v1/pages/"+p.ID+"/lock", nil)
		code, body = w.Code, w.Body.String()
	}
	if code != http.StatusTooManyRequests || !strings.Contains(body, "quá nhanh") {
		t.Errorf("many turns = %d %s", code, body)
	}
}
