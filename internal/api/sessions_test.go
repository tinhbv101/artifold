package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAppsListAndEndSessions(t *testing.T) {
	e := newEnv(t)
	bob, eve := e.signIn("bob@example.com"), e.signIn("eve@example.com")
	again := e.signIn("bob@example.com")
	last := e.signIn("bob@example.com")
	type body struct {
		Sessions []struct {
			ID         int64   `json:"id"`
			App        bool    `json:"app"`
			Browser    string  `json:"browser"`
			System     string  `json:"system"`
			Method     string  `json:"method"`
			Network    string  `json:"network"`
			CreatedAt  string  `json:"created_at"`
			LastUsedAt *string `json:"last_used_at"`
			Current    bool    `json:"current"`
		} `json:"sessions"`
	}
	list := func(c client) body {
		return decode[body](t, c.do(http.MethodGet, "/api/v1/sessions", nil), http.StatusOK)
	}
	w := bob.do(http.MethodGet, "/api/v1/sessions", nil)
	if strings.Contains(w.Body.String(), "hash") || strings.Contains(w.Body.String(), bob.tok) {
		t.Errorf("the list names the token: %s", w.Body)
	}
	got := list(bob)
	if len(got.Sessions) != 3 || !got.Sessions[2].Current || got.Sessions[0].Current || got.Sessions[0].CreatedAt == "" {
		t.Fatalf("sessions = %+v", got)
	}
	path := func(id int64) string { return fmt.Sprintf("/api/v1/sessions/%d", id) }
	theirs := list(eve).Sessions[0].ID
	for _, p := range []string{path(theirs), path(999999), "/api/v1/sessions/x"} {
		if w := bob.do(http.MethodDelete, p, nil); w.Code != http.StatusNotFound {
			t.Errorf("DELETE %s = %d", p, w.Code)
		}
	}
	if w := bob.do(http.MethodDelete, path(got.Sessions[1].ID), nil); w.Code != http.StatusNoContent {
		t.Fatalf("end one = %d %s", w.Code, w.Body)
	}
	if w := again.do(http.MethodGet, "/api/v1/me", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("ended session = %d", w.Code)
	}
	key, _, err := e.keys.Create(context.Background(), bob.id, "k")
	if err != nil {
		t.Fatal(err)
	}
	withKey := bob
	withKey.tok = key
	for _, c := range []struct{ method, path string }{{http.MethodGet, "/api/v1/sessions"}, {http.MethodDelete, "/api/v1/sessions"}, {http.MethodDelete, path(got.Sessions[0].ID)}} {
		if w := withKey.do(c.method, c.path, nil); w.Code != http.StatusForbidden {
			t.Errorf("%s %s with a key = %d", c.method, c.path, w.Code)
		}
	}
	if w := bob.do(http.MethodDelete, "/api/v1/sessions", nil); w.Code != http.StatusNoContent {
		t.Fatalf("end others = %d %s", w.Code, w.Body)
	}
	if w := last.do(http.MethodGet, "/api/v1/me", nil); w.Code != http.StatusUnauthorized {
		t.Errorf("other session = %d", w.Code)
	}
	if n := len(list(bob).Sessions) + len(list(eve).Sessions); n != 2 {
		t.Errorf("sessions left = %d", n)
	}
	if w := withKey.do(http.MethodGet, "/api/v1/me", nil); w.Code != http.StatusOK {
		t.Errorf("the API key after ending sessions = %d", w.Code)
	}
}
