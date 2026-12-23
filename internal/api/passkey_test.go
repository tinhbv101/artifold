package api

import (
	"net/http"
	"testing"

	"teampages/internal/notify"
)

func TestAppsGetAPasskeyNoteTheyCanShow(t *testing.T) {
	e := newEnv(t)
	bob := e.signIn("bob@example.com")
	e.note(bob.id, bob.id, notify.KindPasskey, "", "Laptop")
	e.note(bob.id, bob.id, notify.KindPasskeyRemoved, "", "Laptop")
	got := decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK)
	if len(got.Items) != 2 || *got.Unread != 2 {
		t.Fatalf("notes = %+v", got)
	}
	if n := got.Items[1]; n.Kind != notify.KindAutomation || n.PageID != "" || n.Ref != "pPasskey “Laptop” vừa được thêm vào tài khoản của bạn" {
		t.Errorf("note = %+v", n)
	}
	if n := got.Items[0]; n.Kind != notify.KindAutomation || n.Ref != "pPasskey “Laptop” vừa bị gỡ khỏi tài khoản của bạn" {
		t.Errorf("removal note = %+v", n)
	}
}
