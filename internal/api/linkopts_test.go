package api

import (
	"net/http"
	"testing"
	"time"
)

type linkOptsBody struct {
	PublicURL     string  `json:"public_url"`
	Expires       *string `json:"expires"`
	OpensAt       *string `json:"opens_at"`
	HasPassword   bool    `json:"has_password"`
	GuestComments bool    `json:"guest_comments"`
}

func TestPublicLinkOptionsAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@x.com"), e.signIn("bob@x.com")
	p := alice.createPage("Doc")
	base := "/api/v1/pages/" + p.ID + "/public-link"
	decode[errBody](t, alice.do(http.MethodPatch, base, map[string]any{"guest_comments": true}), http.StatusBadRequest)
	decode[struct{}](t, alice.do(http.MethodPut, base, nil), http.StatusOK)
	day := time.Now().AddDate(0, 0, 5).Format("2006-01-02")
	got := decode[linkOptsBody](t, alice.do(http.MethodPatch, base, map[string]any{"expires": day, "password": "mật khẩu 1", "guest_comments": true}), http.StatusOK)
	if got.Expires == nil || *got.Expires != day || !got.HasPassword || !got.GuestComments || got.PublicURL == "" {
		t.Fatalf("patch = %+v", got)
	}
	got = decode[linkOptsBody](t, alice.do(http.MethodPatch, base, map[string]any{"guest_comments": false}), http.StatusOK)
	if got.Expires == nil || !got.HasPassword || got.GuestComments {
		t.Fatalf("partial patch = %+v", got)
	}
	if g := decode[linkOptsBody](t, alice.do(http.MethodGet, base, nil), http.StatusOK); g.Expires == nil || !g.HasPassword {
		t.Fatalf("get = %+v", g)
	}
	got = decode[linkOptsBody](t, alice.do(http.MethodPatch, base, map[string]any{"expires": "", "clear_password": true}), http.StatusOK)
	if got.Expires != nil || got.HasPassword {
		t.Fatalf("clear = %+v", got)
	}
	opens := time.Now().Add(48 * time.Hour).UTC().Truncate(time.Second)
	got = decode[linkOptsBody](t, alice.do(http.MethodPatch, base, map[string]any{"opens_at": opens.In(time.FixedZone("", 7*3600)).Format(time.RFC3339)}), http.StatusOK)
	if got.OpensAt == nil || *got.OpensAt != opens.Format(time.RFC3339) {
		t.Fatalf("opening time = %+v", got)
	}
	if g := decode[linkOptsBody](t, alice.do(http.MethodGet, base, nil), http.StatusOK); g.OpensAt == nil {
		t.Fatalf("get = %+v", g)
	}
	decode[errBody](t, alice.do(http.MethodPatch, base, map[string]any{"expires": time.Now().Format("2006-01-02")}), http.StatusBadRequest)
	decode[errBody](t, alice.do(http.MethodPatch, base, map[string]any{"opens_at": "2030-01-01"}), http.StatusBadRequest)
	if got = decode[linkOptsBody](t, alice.do(http.MethodPatch, base, map[string]any{"opens_at": ""}), http.StatusOK); got.OpensAt != nil {
		t.Fatalf("opened now = %+v", got)
	}
	decode[errBody](t, alice.do(http.MethodPatch, base, map[string]any{"password": "short"}), http.StatusBadRequest)
	decode[errBody](t, alice.do(http.MethodPatch, base, map[string]any{"expires": "tomorrow"}), http.StatusBadRequest)
	decode[errBody](t, bob.do(http.MethodPatch, base, map[string]any{"guest_comments": true}), http.StatusNotFound)
}
