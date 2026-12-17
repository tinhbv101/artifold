package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestPushDevicesAPI(t *testing.T) {
	e := newEnvWith(t, &fakeCapture{}, func(d *Deps) { d.Push = []string{"fcm"} })
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	ctx := context.Background()
	reg := func(c client, method string, body any, want int) {
		t.Helper()
		w := c.do(method, "/api/v1/push/devices", body)
		if w.Code != want {
			t.Fatalf("%s %v = %d %s, want %d", method, body, w.Code, w.Body, want)
		}
	}
	for _, body := range []any{
		map[string]string{"platform": "gcm", "token": "t"},
		map[string]string{"platform": "apns", "token": "t"},         // APNs off on this server
		map[string]string{"platform": "apns_sandbox", "token": "t"}, // same provider
		map[string]string{"platform": "fcm", "token": ""},
		map[string]string{"platform": "fcm", "token": strings.Repeat("x", 4097)},
		"nope",
	} {
		reg(alice, http.MethodPost, body, http.StatusBadRequest)
	}
	reg(alice, http.MethodPost, map[string]string{"platform": "fcm", "token": strings.Repeat("x", 4096)}, http.StatusNoContent)
	reg(alice, http.MethodPost, map[string]string{"platform": "fcm", "token": "phone-1"}, http.StatusNoContent)
	if d, _ := e.devices.ForUser(ctx, alice.id); len(d) != 2 {
		t.Fatalf("alice devices = %+v", d)
	}
	// Bob signs in on alice's phone: the token is his now.
	reg(bob, http.MethodPost, map[string]string{"platform": "fcm", "token": "phone-1"}, http.StatusNoContent)
	if d, _ := e.devices.ForUser(ctx, bob.id); len(d) != 1 || d[0].Token != "phone-1" {
		t.Fatalf("bob devices = %+v", d)
	}
	// Deleting someone else's token is a no-op.
	reg(alice, http.MethodDelete, map[string]string{"platform": "fcm", "token": "phone-1"}, http.StatusNoContent)
	if d, _ := e.devices.ForUser(ctx, bob.id); len(d) != 1 {
		t.Fatalf("alice removed bob's device: %+v", d)
	}
	reg(bob, http.MethodDelete, map[string]string{"platform": "gcm", "token": "phone-1"}, http.StatusBadRequest)
	reg(bob, http.MethodDelete, map[string]string{"platform": "fcm", "token": "phone-1"}, http.StatusNoContent)
	if d, _ := e.devices.ForUser(ctx, bob.id); len(d) != 0 {
		t.Fatalf("bob devices after delete = %+v", d)
	}

	if w := alice.do(http.MethodGet, "/api/v1/me", nil); !strings.Contains(w.Body.String(), `"push":["fcm"]`) {
		t.Errorf("me = %s", w.Body)
	}
}
