package live

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestPublicTokenRevokedByLinkChange(t *testing.T) {
	e := guestEnv(t)
	ctx := context.Background()
	must(t, e.ps.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true}))
	old := e.pubTok()
	if status, _ := e.guest(t, "GET", old, "198.51.100.1", ""); status != http.StatusOK {
		t.Fatalf("guest list before = %d", status)
	}
	ps, _ := e.stream(t, old, 0)
	must(t, e.ps.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true, Password: "mật khẩu 1"}))
	ps.waitClosed(t)
	if status, _ := e.openStream(t, old, 0); status != http.StatusForbidden {
		t.Errorf("stream with a token from before the password = %d", status)
	}
	if status, _ := e.guest(t, "GET", old, "198.51.100.1", ""); status != http.StatusForbidden {
		t.Errorf("guest list with a token from before the password = %d", status)
	}
	if status, _ := e.openStream(t, e.pubTok(), 0); status != http.StatusOK {
		t.Errorf("stream with a fresh token = %d", status)
	}
	fresh := e.pubTok()
	must(t, e.ps.DisablePublicLink(ctx, e.owner, e.page.ID))
	_, err := e.ps.EnablePublicLink(ctx, e.owner, e.page.ID)
	must(t, err)
	if status, _ := e.openStream(t, fresh, 0); status != http.StatusForbidden {
		t.Errorf("stream with a token from before a re-enable = %d", status)
	}
}

func (e *httpEnv) linkGen() int64 {
	gen, _ := e.ps.PublicLinkGen(context.Background(), e.page.ID)
	return gen
}

func TestGuestLiveCommentCaps(t *testing.T) {
	e := guestEnv(t)
	ctx := context.Background()
	must(t, e.ps.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{GuestComments: true}))
	root := `{"name":"An","text":"x","x":1,"y":1}`
	n := 0
	for n < pages.MaxGuestCommentsPerPage {
		for i := 0; i < pages.GuestCommentsPerLinkHour && n < pages.MaxGuestCommentsPerPage; i++ {
			if status, body := e.guest(t, "POST", e.pubTok(), fmt.Sprintf("203.0.113.%d", i+1), root); status != http.StatusCreated {
				t.Fatalf("post %d = %d %s", n, status, body)
			}
			n++
		}
		if n%pages.GuestCommentsPerLinkHour == 0 {
			if status, _ := e.guest(t, "POST", e.pubTok(), "192.0.2.1", root); status != http.StatusTooManyRequests {
				t.Fatalf("post past the per-link limit = %d", status)
			}
		}
		e.clock.add(time.Hour)
	}
	if status, _ := e.guest(t, "POST", e.pubTok(), "192.0.2.2", root); status != http.StatusTooManyRequests {
		t.Errorf("post past the page cap = %d", status)
	}
}
