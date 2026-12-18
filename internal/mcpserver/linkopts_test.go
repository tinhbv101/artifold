package mcpserver

import (
	"testing"
	"time"
)

func TestMCP_PublicLinkOptions(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	day, on := time.Now().AddDate(0, 0, 4).Format("2006-01-02"), true
	var link PublicLinkOut
	mustCall(t, cs, "public_link", PublicLinkIn{ID: pub.ID, Enabled: true, Expires: &day, Password: "mật khẩu 1", GuestComments: &on}, &link)
	if link.PublicURL == "" || link.Expires != day || !link.HasPassword || !link.GuestComments {
		t.Fatalf("link = %+v", link)
	}
	mustCall(t, cs, "public_link", PublicLinkIn{ID: pub.ID, Enabled: true}, &link)
	if link.Expires != day || !link.HasPassword || !link.GuestComments {
		t.Fatalf("enable without options changed them: %+v", link)
	}
	none := ""
	var cleared PublicLinkOut
	mustCall(t, cs, "public_link", PublicLinkIn{ID: pub.ID, Enabled: true, Expires: &none, ClearPassword: true}, &cleared)
	if cleared.Expires != "" || cleared.HasPassword || !cleared.GuestComments {
		t.Fatalf("cleared = %+v", cleared)
	}
	if msg := call(t, cs, "public_link", PublicLinkIn{ID: pub.ID, Enabled: true, Password: "short"}, nil); msg == "" {
		t.Error("short password accepted")
	}
}

func TestMCP_PublicLinkBadOptionsLeaveLinkOff(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	bad := "31/12/2030"
	for _, in := range []PublicLinkIn{{ID: pub.ID, Enabled: true, Password: "short"}, {ID: pub.ID, Enabled: true, Expires: &bad}} {
		if msg := call(t, cs, "public_link", in, nil); msg == "" {
			t.Fatalf("bad options accepted: %+v", in)
		}
		var s SharingOut
		mustCall(t, cs, "sharing", IDIn{ID: pub.ID}, &s)
		if s.PublicURL != "" {
			t.Fatalf("a refused call left the link on: %q", s.PublicURL)
		}
	}
}
