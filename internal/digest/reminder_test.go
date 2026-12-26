package digest

import (
	"context"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestNoteLineOfAReminder(t *testing.T) {
	s := &Service{o: Options{AppOrigin: "https://app.example.test"}}
	it := notify.Item{Note: notify.Note{Kind: notify.KindReminder, PageID: "p1", Ref: "tx"}, PageTitle: "Plan", ActorName: "An", Memo: "call An"}
	if text, frag := noteLine(it, "en"); text != "Your reminder about a comment: “Plan” – call An" || s.noteLink(it, frag) != "https://app.example.test/a/p1#thread=x" {
		t.Errorf("line = %q %q", text, s.noteLink(it, frag))
	}
	lost := notify.Item{Note: notify.Note{Kind: notify.KindReminder}, ActorName: "An", Memo: "call An"}
	if text, frag := noteLine(lost, "en"); text != "Your reminder about a page that can no longer be opened – call An" || s.noteLink(lost, frag) != "https://app.example.test/activity" {
		t.Errorf("line of a lost page = %q %q", text, s.noteLink(lost, frag))
	}
}

func TestNoDigestForPeopleWhoAreNoLongerAdmitted(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, gone, guest := e.user(t, "owner@example.test", "Chủ"), e.user(t, "gone@example.test", "An"), e.user(t, "guest@out.test", "Khách")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	if err := e.ps.SetShare(ctx, owner, p.ID, gone.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.users.RemoveAllowed(ctx, guest.Email); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.InviteGuest(ctx, owner, p.ID, guest.Email, "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	later := notify.NewStore(e.svc.o.DB, func() time.Time { return time.Now().Add(2 * time.Hour) })
	for _, u := range []auth.User{gone, guest} {
		e.setFreq(t, u.ID, Daily, at(18, 7, 0))
		if _, err := e.notes.AddReminder(ctx, e.ps, u.ID, notify.Reminder{PageID: p.ID, Note: "gọi An", At: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	if fired, err := later.FireReminders(ctx); err != nil || len(fired) != 2 {
		t.Fatalf("fired = %+v %v", fired, err)
	}
	e.run(at(18, 8, 0))
	if len(e.sender.sent) != 2 {
		t.Fatalf("sent %d while both are admitted", len(e.sender.sent))
	}
	if err := e.users.RemoveAllowed(ctx, gone.Email); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.o.DB.Exec(`UPDATE page_guests SET expires_at = 1`); err != nil {
		t.Fatal(err)
	}
	e.run(at(19, 8, 0))
	e.run(at(20, 8, 0))
	if len(e.sender.sent) != 2 {
		t.Errorf("sent %d more after both lost access", len(e.sender.sent)-2)
	}
	if err := e.users.AddAllowed(ctx, gone.Email); err != nil {
		t.Fatal(err)
	}
	e.run(at(20, 9, 0))
	if len(e.sender.sent) != 3 || e.sender.sent[2].to != gone.Email {
		t.Errorf("sent %d after one came back", len(e.sender.sent)-2)
	}
}
