package push

import (
	"context"
	"strings"
	"testing"
	"time"

	"teampages/internal/notify"
)

func TestWorkerPushesARemindersPageButNeverItsNote(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.devices.Register(ctx, f.bob.ID, 0, "fcm", "tok"); err != nil {
		t.Fatal(err)
	}
	rec := &recSender{}
	w, _, _ := newWorker(t, f, rec)
	now := time.Now()
	st := notify.NewStore(f.d, func() time.Time { return now })
	fire := func() []notify.Note {
		t.Helper()
		if _, err := st.AddReminder(ctx, f.ps, f.bob.ID, notify.Reminder{PageID: f.page.ID, Note: "bí mật", At: now.Add(time.Minute)}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Hour)
		notes, err := st.FireReminders(ctx)
		if err != nil || len(notes) != 1 {
			t.Fatalf("fired = %+v %v", notes, err)
		}
		return notes
	}
	w.deliver(ctx, fire()[0])
	late := fire()
	if err := f.ps.RemoveShare(ctx, f.alice, f.page.ID, f.bob.Email); err != nil {
		t.Fatal(err)
	}
	w.deliver(ctx, late[0])
	calls := rec.calls()
	if len(calls) != 2 {
		t.Fatalf("sends = %+v", calls)
	}
	if m := calls[0].msg; m.Title != "Kế hoạch" || m.Body != "Lời nhắc của bạn" || m.PageID != f.page.ID || m.Kind != notify.KindAutomation || m.Ref != "a" || m.Badge != 1 {
		t.Errorf("message = %+v", m)
	}
	if m := calls[1].msg; m.Title != "Artifold" || m.Body != "Lời nhắc về một trang không còn mở được" || m.PageID != "" || m.Ref != "p" || m.Badge != 2 {
		t.Errorf("message about a lost page = %+v", m)
	}
	for _, c := range calls {
		if strings.Contains(c.msg.Title+c.msg.Body+c.msg.Ref+c.msg.Collapse, "bí mật") {
			t.Errorf("the note left the server: %+v", c.msg)
		}
	}
	if calls[0].msg.Collapse == calls[1].msg.Collapse {
		t.Error("two reminders would replace each other")
	}
}
