package web

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestADialogLoadedEarlierKeepsWhatWasSetElsewhere(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@x.com")
	p, _ := linkFor(t, e, owner, "Kế hoạch")
	dialog := owner.get("/a/" + p.ID + "/share").Body.String()
	for _, name := range []string{"opens", "expires", "guests"} {
		fields := regexp.MustCompile(`<input[^>]* name="`+name+`"[^>]*>`).FindAllString(dialog, -1)
		if len(fields) != 1 || !strings.Contains(fields[0], " disabled") || !strings.Contains(dialog, `data-sends="`+name+`"`) {
			t.Errorf("the untouched dialog sends %s: %q", name, fields)
		}
	}
	opens, until := time.Now().Add(26*time.Hour).Truncate(time.Second), time.Now().Add(96*time.Hour).Truncate(time.Second)
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{OpensAt: opens, ExpiresAt: until, GuestComments: true})
	save := func(form string) pages.LinkOptions {
		t.Helper()
		w := owner.do(http.MethodPost, "/a/"+p.ID+"/public/options", strings.NewReader(form), "application/x-www-form-urlencoded", true, "HX-Request", "true")
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d %s", form, w.Code, w.Body)
		}
		o, err := e.ps.PublicLinkOptions(ctx, owner.user, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	if o := save("password=mat-khau-1"); !o.HasPassword || !o.OpensAt.Equal(opens) || !o.ExpiresAt.Equal(until) || !o.GuestComments {
		t.Errorf("a password change cleared something else: %+v", o)
	}
	if o := save("password=&guests=0"); o.GuestComments || !o.OpensAt.Equal(opens) || !o.ExpiresAt.Equal(until) {
		t.Errorf("guests off = %+v", o)
	}
	if o := save("password=&expires="); !o.ExpiresAt.IsZero() || !o.OpensAt.Equal(opens) {
		t.Errorf("no expiry = %+v", o)
	}
}
