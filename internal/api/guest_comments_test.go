package api

import (
	"context"
	"net/http"
	"path"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func TestDeletingACommentNeverPicksTheOtherKind(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	p := alice.createPage("Doc")
	base := "/api/v1/pages/" + p.ID
	decode[struct{}](t, alice.do(http.MethodPut, base+"/public-link", nil), http.StatusOK)
	link := decode[linkOptsBody](t, alice.do(http.MethodPatch, base+"/public-link", map[string]any{"guest_comments": true}), http.StatusOK)
	if _, err := e.ps.AddGuestComment(context.Background(), path.Base(link.PublicURL), "Khách", "của khách"); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetTeamAccess(context.Background(), auth.User{ID: alice.id}, p.ID, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	type comment struct {
		ID    int64 `json:"id"`
		Guest bool  `json:"guest"`
	}
	own := decode[comment](t, bob.do(http.MethodPost, base+"/comments", map[string]any{"body": "của Bob"}), http.StatusCreated)
	at := base + "/comments/" + jsonID(own.ID)
	decode[errBody](t, alice.do(http.MethodDelete, at, nil), http.StatusBadRequest)
	decode[errBody](t, alice.do(http.MethodDelete, at+"?guest=x", nil), http.StatusBadRequest)
	if w := bob.do(http.MethodDelete, at+"?guest=true", nil); w.Code != http.StatusForbidden {
		t.Errorf("a viewer deletes a guest comment = %d", w.Code)
	}
	if w := bob.do(http.MethodDelete, at, nil); w.Code != http.StatusNoContent {
		t.Errorf("a viewer deletes their own = %d %s", w.Code, w.Body)
	}
	got := decode[struct{ Comments []comment }](t, alice.do(http.MethodGet, base+"/comments", nil), http.StatusOK)
	if len(got.Comments) != 1 || !got.Comments[0].Guest {
		t.Fatalf("left = %+v", got)
	}
	if w := alice.do(http.MethodDelete, at+"?guest=true", nil); w.Code != http.StatusNoContent {
		t.Errorf("the owner deletes the guest's = %d", w.Code)
	}
}
