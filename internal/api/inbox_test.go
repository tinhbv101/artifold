package api

import (
	"net/http"
	"strconv"
	"testing"
)

type snoozedNote struct {
	ID           int64  `json:"id"`
	SnoozedUntil string `json:"snoozed_until"`
}

func TestSnoozeAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	p := alice.createPage("Doc")
	decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/shares", map[string]string{"email": "bob@example.com", "role": "viewer"}), http.StatusNoContent)
	e.note(bob.id, alice.id, "comment", p.ID, "c1")
	e.note(bob.id, alice.id, "mention", p.ID, "c2")
	list := decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK)
	id := list.Items[0].ID

	snooze := func(c client, body map[string]any, status int) notesBody {
		t.Helper()
		return decode[notesBody](t, c.do(http.MethodPost, "/api/v1/notifications/snooze", body), status)
	}
	if got := snooze(bob, map[string]any{"id": id, "preset": "tomorrow"}, http.StatusOK); got.Unread == nil || *got.Unread != 1 {
		t.Fatalf("snooze = %+v", got)
	}
	if got := decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK); len(got.Items) != 1 || got.Items[0].ID == id {
		t.Fatalf("list after snooze = %+v", got.Items)
	}
	snoozed := decode[struct{ Items []snoozedNote }](t, bob.do(http.MethodGet, "/api/v1/notifications?snoozed=1", nil), http.StatusOK)
	if len(snoozed.Items) != 1 || snoozed.Items[0].ID != id || snoozed.Items[0].SnoozedUntil == "" {
		t.Fatalf("snoozed list = %+v", snoozed)
	}
	decode[errBody](t, alice.do(http.MethodPost, "/api/v1/notifications/snooze", map[string]any{"id": id, "preset": "1h"}), http.StatusNotFound)
	decode[errBody](t, bob.do(http.MethodPost, "/api/v1/notifications/snooze", map[string]any{"id": id, "preset": "someday"}), http.StatusBadRequest)
	if got := snooze(bob, map[string]any{"id": id, "preset": "off"}, http.StatusOK); *got.Unread != 2 {
		t.Fatalf("unsnooze unread = %d", *got.Unread)
	}
}

func TestWatchAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob, carol := e.signIn("alice@example.com"), e.signIn("bob@example.com"), e.signIn("carol@example.com")
	p := alice.createPage("Doc")
	decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/shares", map[string]string{"email": "bob@example.com", "role": "viewer"}), http.StatusNoContent)
	path := "/api/v1/pages/" + p.ID + "/watch"
	type mode struct{ Mode string }
	if got := decode[mode](t, bob.do(http.MethodGet, path, nil), http.StatusOK); got.Mode != "default" {
		t.Fatalf("default mode = %+v", got)
	}
	if got := decode[mode](t, bob.do(http.MethodPut, path, map[string]string{"mode": "mute"}), http.StatusOK); got.Mode != "mute" {
		t.Fatalf("put = %+v", got)
	}
	if got := decode[mode](t, bob.do(http.MethodGet, path, nil), http.StatusOK); got.Mode != "mute" {
		t.Fatalf("after put = %+v", got)
	}
	decode[errBody](t, bob.do(http.MethodPut, path, map[string]string{"mode": "loud"}), http.StatusBadRequest)
	decode[errBody](t, carol.do(http.MethodGet, path, nil), http.StatusNotFound)
	decode[errBody](t, carol.do(http.MethodPut, path, map[string]string{"mode": "watch"}), http.StatusNotFound)
}

func TestMyThreadsAPI(t *testing.T) {
	e := newEnv(t)
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	p := alice.createPage("Doc")
	hidden := alice.createPage("Hidden")
	share := func(id string) {
		decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+id+"/shares", map[string]string{"email": "bob@example.com", "role": "editor"}), http.StatusNoContent)
	}
	share(p.ID)
	share(hidden.ID)
	decode[struct{}](t, bob.do(http.MethodPost, "/api/v1/pages/"+p.ID+"/comments", map[string]string{"body": "góp ý"}), http.StatusCreated)
	decode[struct{}](t, bob.do(http.MethodPost, "/api/v1/pages/"+hidden.ID+"/comments", map[string]string{"body": "bí mật"}), http.StatusCreated)
	decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/pages/"+hidden.ID+"/shares/bob@example.com", nil), http.StatusNoContent)

	type thread struct {
		PageID    string `json:"page_id"`
		PageTitle string `json:"page_title"`
		Kind      string `json:"kind"`
		Ref       string `json:"ref"`
		Snippet   string `json:"snippet"`
		UpdatedAt string `json:"updated_at"`
		Unread    bool   `json:"unread"`
	}
	got := decode[struct {
		Items []thread
	}](t, bob.do(http.MethodGet, "/api/v1/my-threads", nil), http.StatusOK)
	if len(got.Items) != 1 {
		t.Fatalf("threads = %+v", got.Items)
	}
	th := got.Items[0]
	if th.PageID != p.ID || th.PageTitle != "Doc" || th.Snippet != "góp ý" || th.Ref == "" || th.Ref[0] != 'c' || th.UpdatedAt == "" {
		t.Fatalf("thread = %+v", th)
	}
	if _, err := strconv.ParseInt(th.Ref[1:], 10, 64); err != nil {
		t.Fatalf("ref = %q", th.Ref)
	}
}
