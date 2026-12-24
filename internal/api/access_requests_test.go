package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"teampages/internal/apikey"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

type accessRequests struct {
	Requests []struct {
		ID        int64  `json:"id"`
		PageID    string `json:"page_id"`
		PageTitle string `json:"page_title"`
		Name      string `json:"name"`
		Email     string `json:"email"`
		Note      string `json:"note"`
		CreatedAt string `json:"created_at"`
	} `json:"requests"`
}

const accessPath = "/api/v1/access-requests"

func TestAppsAskForAccessAndDecide(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, bob := e.signIn("owner@example.com"), e.signIn("bob@example.com")
	me, err := e.store.UserByID(ctx, owner.id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.ps.Create(ctx, me, "Mật", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{p.ID, "00000000-0000-4000-8000-000000000000", "x", "", p.ID} {
		if w := bob.do(http.MethodPost, accessPath, map[string]string{"page_id": id, "note": "nhờ <b>bạn</b>"}); w.Code != http.StatusAccepted || w.Body.Len() != 0 {
			t.Errorf("ask %q = %d %s", id, w.Code, w.Body)
		}
	}
	list := func(c client, query string) accessRequests {
		t.Helper()
		return decode[accessRequests](t, c.do(http.MethodGet, accessPath+query, nil), http.StatusOK)
	}
	if got := list(bob, ""); got.Requests == nil || len(got.Requests) != 0 {
		t.Errorf("the asker's list = %+v", got)
	}
	got := list(owner, "?page_id="+p.ID).Requests
	if len(got) != 1 || got[0].PageID != p.ID || got[0].PageTitle != "Mật" || got[0].Email != "bob@example.com" || got[0].Name != "Name bob@example.com" || got[0].Note != "nhờ <b>bạn</b>" || got[0].CreatedAt == "" {
		t.Fatalf("requests = %+v", got)
	}
	if n := len(list(owner, "?page_id=x").Requests); n != 0 {
		t.Errorf("%d requests for another page", n)
	}
	decide := fmt.Sprintf("%s/%d/decide", accessPath, got[0].ID)
	for _, path := range []string{decide, accessPath + "/999/decide", accessPath + "/x/decide"} {
		if w := bob.do(http.MethodPost, path, map[string]string{"role": "editor"}); w.Code != http.StatusNotFound {
			t.Errorf("the asker on %s = %d", path, w.Code)
		}
	}
	if w := owner.do(http.MethodPost, decide, map[string]string{"role": ""}); w.Code != http.StatusBadRequest {
		t.Errorf("no role = %d", w.Code)
	}
	if w := owner.do(http.MethodPost, decide, map[string]string{"role": "viewer"}); w.Code != http.StatusNoContent {
		t.Errorf("approve = %d %s", w.Code, w.Body)
	}
	if w := bob.do(http.MethodGet, "/api/v1/pages/"+p.ID, nil); w.Code != http.StatusOK {
		t.Errorf("bob opens the page = %d", w.Code)
	}
	if w := owner.do(http.MethodPost, decide, map[string]string{"role": "none"}); w.Code != http.StatusConflict {
		t.Errorf("second decision = %d", w.Code)
	}
}

func TestAPIKeysCannotAskOrDecide(t *testing.T) {
	e := newEnv(t)
	for _, scope := range apikey.Scopes {
		key := e.scopedKey(scope+"@example.com", scope)
		for _, c := range []struct{ method, path string }{{http.MethodPost, accessPath}, {http.MethodGet, accessPath}, {http.MethodPost, accessPath + "/1/decide"}} {
			if w := key.do(c.method, c.path, map[string]string{"page_id": "x", "role": "viewer"}); w.Code != http.StatusNotFound {
				t.Errorf("%s key: %s %s = %d", scope, c.method, c.path, w.Code)
			}
		}
	}
}

func TestAppsGetAnAccessNoteTheyCanShow(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, bob := e.signIn("owner@example.com"), e.signIn("bob@example.com")
	me, err := e.store.UserByID(ctx, owner.id)
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.ps.Create(ctx, me, "Mật", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	e.note(owner.id, bob.id, notify.KindAccessRequest, p.ID, "x3")
	got := decode[notesBody](t, owner.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK)
	if len(got.Items) != 1 || got.Items[0].Kind != notify.KindAutomation || got.Items[0].PageID != p.ID || got.Items[0].Ref != "aName bob@example.com xin quyền xem trang của bạn" {
		t.Errorf("notes = %+v", got.Items)
	}
}
