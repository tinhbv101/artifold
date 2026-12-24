package api

import (
	"context"
	"net/http"
	"testing"

	"teampages/internal/apikey"
	"teampages/internal/pages"
)

const readPath = "/api/v1/read-requests"

type readRequests struct {
	Requests []struct {
		PageID    string `json:"page_id"`
		PageTitle string `json:"page_title"`
		Round     int    `json:"round"`
		Asker     string `json:"asker"`
		Due       string `json:"due"`
		CreatedAt string `json:"created_at"`
	} `json:"requests"`
}

func TestAppsListAndConfirmReading(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, bob := e.signIn("owner@example.com"), e.signIn("bob@example.com")
	me, err := e.store.UserByID(ctx, owner.id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.ps.Create(ctx, me, "Nội quy", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, me, p.ID, "bob@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	ask := func() {
		t.Helper()
		if _, err := e.ps.AskRead(ctx, me, p.ID, pages.ReadAsk{Everyone: true, Due: "2999-01-02"}); err != nil {
			t.Fatal(err)
		}
	}
	list := func(c client) readRequests {
		t.Helper()
		return decode[readRequests](t, c.do(http.MethodGet, readPath, nil), http.StatusOK)
	}
	confirm := func(c client, round int) int {
		return c.do(http.MethodPost, readPath+"/"+p.ID+"/confirm", map[string]int{"round": round}).Code
	}
	if got := list(bob).Requests; got == nil || len(got) != 0 {
		t.Errorf("nothing to read = %+v", got)
	}
	ask()
	got := list(bob).Requests
	if len(got) != 1 || got[0].PageID != p.ID || got[0].PageTitle != "Nội quy" || got[0].Round != 1 || got[0].Asker != "Name owner@example.com" || got[0].Due != "2999-01-02" || got[0].CreatedAt == "" {
		t.Fatalf("to read = %+v", got)
	}
	if n := len(list(owner).Requests); n != 0 {
		t.Errorf("the asker has %d to read", n)
	}
	if _, err := e.ps.NewVersion(ctx, me, p.ID, 1, []pages.File{{Path: "index.html", Data: []byte("y")}}, nil); err != nil {
		t.Fatal(err)
	}
	ask()
	for _, c := range []struct {
		who    client
		round  int
		status int
	}{{bob, 1, http.StatusConflict}, {owner, 2, http.StatusNotFound}, {bob, 0, http.StatusNotFound}, {bob, 2, http.StatusNoContent}, {bob, 2, http.StatusNoContent}} {
		if got := confirm(c.who, c.round); got != c.status {
			t.Errorf("round %d = %d, want %d", c.round, got, c.status)
		}
	}
	if n := len(list(bob).Requests); n != 0 {
		t.Errorf("%d left to read", n)
	}
	for _, scope := range apikey.Scopes {
		key := e.scopedKey("bob@example.com", scope)
		if w := key.do(http.MethodGet, readPath, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s key lists = %d", scope, w.Code)
		}
		if got := confirm(key, 2); got != http.StatusNotFound {
			t.Errorf("%s key confirms = %d", scope, got)
		}
	}
}
