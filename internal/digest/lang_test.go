package digest

import (
	"context"
	"mime"
	"strings"
	"testing"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestDigestFollowsTheRecipientsLanguage(t *testing.T) {
	e := newEnv(t)
	owner, an := e.user(t, "owner@example.test", "Owner"), e.user(t, "an@example.test", "An")
	if err := e.users.SetLang(context.Background(), an.ID, "en"); err != nil {
		t.Fatal(err)
	}
	p := e.page(t, owner, "Plan", "<p>x</p>")
	if err := e.ps.SetShare(context.Background(), owner, p.ID, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.setFreq(t, an.ID, Daily, at(18, 7, 0))
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "mention", PageID: p.ID})
	e.run(at(18, 8, 10))
	if len(e.sender.sent) != 1 {
		t.Fatalf("sent %d", len(e.sender.sent))
	}
	h, text := textPart(t, e.sender.sent[0].msg)
	subject, _ := new(mime.WordDecoder).DecodeHeader(h.Get("Subject"))
	if !strings.Contains(subject, "today") {
		t.Errorf("subject = %q", subject)
	}
	for _, w := range []string{"Hi An", "Owner mentioned you in “Plan”", "Unread notifications", "Unsubscribe"} {
		if !strings.Contains(text, w) {
			t.Errorf("text lacks %q:\n%s", w, text)
		}
	}
	if strings.Contains(text, "nhắc bạn") {
		t.Errorf("vietnamese left:\n%s", text)
	}
}
