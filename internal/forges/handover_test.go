package forges

import (
	"context"
	"net/http"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func (e *env) handOver(t *testing.T, from, to auth.User, id string, keep pages.Role) {
	t.Helper()
	req := pages.HandoverRequest{IDs: []string{id}, To: to.Email, Keep: keep}
	h, err := e.ps.PlanHandover(context.Background(), from, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Confirm = h.Hash
	if _, err := e.ps.HandOver(context.Background(), from, req); err != nil {
		t.Fatal(err)
	}
}

func TestAForgeHookOfTheOldOwnerFollowsTheirRoleAfterAHandover(t *testing.T) {
	const mr = "https://gitlab.com/grp/sub/svc/-/merge_requests/3"
	for keep, want := range map[pages.Role]int{pages.RoleEdit: http.StatusOK, pages.RoleView: http.StatusForbidden, pages.RoleNone: http.StatusForbidden} {
		t.Run(keep.String(), func(t *testing.T) {
			e := newEnv(t)
			owner, heir := e.user(t, "owner@example.com"), e.user(t, "heir@example.com")
			p := e.board(t, owner, mr)
			_, tok, secret, err := e.svc.CreateHook(context.Background(), owner, p.ID, "col1")
			if err != nil {
				t.Fatal(err)
			}
			e.handOver(t, owner, heir, p.ID, keep)
			body := `{"object_kind":"merge_request","object_attributes":{"action":"merge","state":"merged","url":"` + mr + `"}}`
			if w := e.deliver(tok, body, map[string]string{"X-Gitlab-Token": secret, "X-Gitlab-Event": "Merge Request Hook"}); w.Code != want {
				t.Errorf("hook = %d, want %d", w.Code, want)
			}
		})
	}
}
