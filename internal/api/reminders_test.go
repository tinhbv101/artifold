package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/notify"
)

type remindersBody struct{ Items []reminderJSON }

func TestRemindersAPI(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	alice, bob := e.signIn("alice@example.com"), e.signIn("bob@example.com")
	p, secret := alice.createPage("Doc"), alice.createPage("Secret")
	decode[struct{}](t, alice.do(http.MethodPut, "/api/v1/pages/"+p.ID+"/shares", map[string]string{"email": "bob@example.com", "role": "viewer"}), http.StatusNoContent)
	at := time.Now().Add(time.Hour).In(time.FixedZone("", 7*3600)).Format(time.RFC3339)
	post := "/api/v1/pages/" + p.ID + "/reminders"
	for _, body := range []map[string]any{{}, {"at": "tomorrow"}, {"at": "2027-01-04T09:00:00"}, {"at": "2001-01-01T09:00:00Z"}, {"at": at, "ref": "c1"}, {"at": at, "note": strings.Repeat("x", 301)}} {
		decode[errBody](t, bob.do(http.MethodPost, post, body), http.StatusBadRequest)
	}
	decode[errBody](t, bob.do(http.MethodPost, "/api/v1/pages/"+secret.ID+"/reminders", map[string]any{"at": at}), http.StatusNotFound)
	made := decode[reminderJSON](t, bob.do(http.MethodPost, post, map[string]any{"at": at, "note": "call"}), http.StatusCreated)
	if made.ID == 0 || made.PageTitle != "Doc" || made.Note != "call" || !strings.HasSuffix(made.At, "Z") {
		t.Fatalf("made = %+v", made)
	}
	list := func(c client) []reminderJSON {
		t.Helper()
		return decode[remindersBody](t, c.do(http.MethodGet, "/api/v1/reminders", nil), http.StatusOK).Items
	}
	if got := list(alice); got == nil || len(got) != 0 {
		t.Errorf("the owner sees %+v", got)
	}
	one := "/api/v1/reminders/" + strconv.FormatInt(made.ID, 10)
	decode[errBody](t, alice.do(http.MethodPatch, one, map[string]any{"note": "mine"}), http.StatusNotFound)
	decode[errBody](t, alice.do(http.MethodDelete, one, nil), http.StatusNotFound)
	decode[struct{}](t, bob.do(http.MethodPatch, one, map[string]any{"note": ""}), http.StatusNoContent)
	decode[errBody](t, bob.do(http.MethodPatch, one, map[string]any{"at": "2001-01-01T09:00:00Z"}), http.StatusBadRequest)
	if got := list(bob); len(got) != 1 || got[0].Note != "" || got[0].At != made.At {
		t.Errorf("list = %+v", got)
	}
	decode[struct{}](t, bob.do(http.MethodDelete, one, nil), http.StatusNoContent)
	decode[errBody](t, bob.do(http.MethodDelete, one, nil), http.StatusNotFound)

	for _, note := range []string{"open", "lost"} {
		decode[reminderJSON](t, bob.do(http.MethodPost, post, map[string]any{"at": at, "note": note}), http.StatusCreated)
		if _, err := notify.NewStore(e.db, func() time.Time { return time.Now().Add(2 * time.Hour) }).FireReminders(ctx); err != nil {
			t.Fatal(err)
		}
		if note == "lost" {
			decode[struct{}](t, alice.do(http.MethodDelete, "/api/v1/pages/"+p.ID+"/shares/bob@example.com", nil), http.StatusNoContent)
		}
		got := decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK).Items[0]
		want := noteBody{Kind: "automation", PageID: p.ID, PageTitle: "Doc", Ref: "aLời nhắc của bạn: open"}
		if note == "lost" {
			want = noteBody{Kind: "automation", Ref: "pLời nhắc về một trang không còn mở được: lost"}
		}
		if got.Kind != want.Kind || got.PageID != want.PageID || got.PageTitle != want.PageTitle || got.Ref != want.Ref {
			t.Errorf("note = %+v, want %+v", got, want)
		}
	}
	if got := decode[notesBody](t, alice.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK); len(got.Items) != 0 {
		t.Errorf("the owner was told: %+v", got.Items)
	}
}

func TestRemindersWithAKey(t *testing.T) {
	e := newEnv(t)
	alice := e.signIn("alice@example.com")
	p := alice.createPage("Doc")
	at := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for scope, want := range map[string]int{apikey.ScopeFull: http.StatusCreated, apikey.ScopeRead: http.StatusForbidden, apikey.ScopeClips: http.StatusForbidden} {
		c := e.scopedKey("alice@example.com", scope)
		if w := c.do(http.MethodPost, "/api/v1/pages/"+p.ID+"/reminders", map[string]any{"at": at}); w.Code != want {
			t.Errorf("%s key adds = %d", scope, w.Code)
		}
	}
	if w := e.scopedKey("alice@example.com", apikey.ScopeRead).do(http.MethodGet, "/api/v1/reminders", nil); w.Code != http.StatusOK {
		t.Errorf("a read key lists = %d", w.Code)
	}
}
