package api

import (
	"net/http"
	"testing"

	"teampages/internal/notify"
)

func TestAppsGetAHandoverNoteTheyCanShow(t *testing.T) {
	e := newEnv(t)
	owner, bob := e.signIn("owner@example.com"), e.signIn("bob@example.com")
	e.note(owner.id, bob.id, notify.KindOwner, "", `{"n":3,"to":"Bình"}`)
	got := decode[notesBody](t, owner.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK)
	if len(got.Items) != 1 || got.Items[0].Kind != notify.KindAutomation || got.Items[0].Ref != "p3 trang của bạn đã được chuyển cho Bình." {
		t.Errorf("notes = %+v", got.Items)
	}
}
