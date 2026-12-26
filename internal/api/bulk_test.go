package api

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestAppsGetABatchNoteTheyCanShow(t *testing.T) {
	e := newEnv(t)
	owner, bob := e.signIn("owner@example.com"), e.signIn("bob@example.com")
	ctx := context.Background()
	u, err := e.store.UserByID(ctx, owner.id)
	if err != nil {
		t.Fatal(err)
	}
	var ids []any
	for _, title := range []string{"Một", "Hai", "Kín"} {
		p, err := e.ps.Create(ctx, u, title, []pages.File{{Path: "index.html", Data: []byte("x")}})
		if err != nil {
			t.Fatal(err)
		}
		if title != "Kín" {
			err = e.ps.SetShare(ctx, u, p.ID, "bob@example.com", pages.RoleView)
		}
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, p.ID)
	}
	e.note(bob.id, owner.id, notify.KindBulk, "", fmt.Sprintf(`{"shared":[{"id":%q},{"id":%q},{"id":%q}]}`, ids...))
	got := decode[notesBody](t, bob.do(http.MethodGet, "/api/v1/notifications", nil), http.StatusOK)
	if len(got.Items) != 1 || *got.Unread != 1 || got.Items[0].Kind != notify.KindAutomation || got.Items[0].PageID != "" || got.Items[0].Ref != "pName owner@example.com đã chia sẻ 2 trang với bạn: “Một”, “Hai”" {
		t.Errorf("notes = %+v", got)
	}
}
