package web

import (
	"net/http"
	"net/url"
	"strconv"
	"testing"

	"teampages/internal/pages"
)

func TestPlainGuestCommentsLimitedPerLink(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "P")
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{GuestComments: true})
	post := func(ip string) int {
		v := newVisitor(e.srv, ip)
		return v.send(http.MethodPost, "/p/"+tok+"/comments", url.Values{"name": {"An"}, "body": {"hi"}, "gt": {guestFormToken(testCfg.SigningKey, tok)}}).Code
	}
	for i := range pages.GuestCommentsPerLinkHour {
		if code := post("203.0.113." + strconv.Itoa(i+1)); code != http.StatusSeeOther {
			t.Fatalf("post %d = %d", i, code)
		}
	}
	if code := post("192.0.2.200"); code != http.StatusTooManyRequests {
		t.Errorf("over the per-link limit = %d", code)
	}
}
