package notify

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type openPages map[string]pages.Page

func (o openPages) Access(_ context.Context, _ int64, id string) (pages.Page, error) {
	p, ok := o[id]
	if !ok {
		return pages.Page{}, pages.ErrNotFound
	}
	return p, nil
}

func (o openPages) VisibleTitles(context.Context, auth.User, []string) (map[string]string, error) {
	return nil, nil
}

var plan = openPages{"p1": {ID: "p1", Title: "Kế hoạch"}}

func mustRemind(t *testing.T, s *Store, user int64, r Reminder) Reminder {
	t.Helper()
	out, err := s.AddReminder(context.Background(), plan, user, r)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func mustExec(t *testing.T, d *sql.DB, q string, args ...any) {
	t.Helper()
	if _, err := d.Exec(q, args...); err != nil {
		t.Fatal(err)
	}
}

func TestAReminderArrivesOnceAtItsTime(t *testing.T) {
	s, _, now := newTestStore(t)
	ctx := context.Background()
	r := mustRemind(t, s, 1, Reminder{PageID: "p1", Note: "  gọi \n An ", At: now.Add(time.Hour)})
	if r.ID == 0 || r.PageTitle != "Kế hoạch" || r.Note != "gọi An" || r.Lost {
		t.Fatalf("added = %+v", r)
	}
	if got, err := s.FireReminders(ctx); err != nil || len(got) != 0 {
		t.Fatalf("before its time = %+v %v", got, err)
	}
	*now = now.Add(400 * 24 * time.Hour)
	got, err := s.FireReminders(ctx)
	if err != nil || len(got) != 1 || got[0].UserID != 1 || got[0].ActorID != 1 || got[0].Kind != KindReminder || got[0].ID == 0 {
		t.Fatalf("fired = %+v %v", got, err)
	}
	if again, err := s.FireReminders(ctx); err != nil || len(again) != 0 {
		t.Fatalf("fired again = %+v %v", again, err)
	}
	if err := s.Purge(ctx); err != nil {
		t.Fatal(err)
	}
	items, unread, err := s.Feed(ctx, plan, namer{}, 1, 0, 10)
	if err != nil || unread != 1 || len(items) != 1 {
		t.Fatalf("feed = %+v %d %v", items, unread, err)
	}
	if it := items[0]; it.PageTitle != "Kế hoạch" || it.Memo != "gọi An" || it.Ref != "" || !it.CreatedAt.Equal(*now) || ReminderPhrase(it.Note) != "Lời nhắc của bạn" {
		t.Errorf("item = %+v", it)
	}
	if left, err := s.Reminders(ctx, plan, 1); err != nil || len(left) != 0 {
		t.Errorf("still open = %+v %v", left, err)
	}
}

func TestAFailedSendKeepsTheReminder(t *testing.T) {
	s, d, now := newTestStore(t)
	ctx := context.Background()
	mustRemind(t, s, 1, Reminder{PageID: "p1", At: now.Add(time.Minute)})
	mustRemind(t, s, 2, Reminder{PageID: "p1", At: now.Add(time.Minute)})
	*now = now.Add(time.Hour)
	mustExec(t, d, `CREATE TRIGGER broken BEFORE INSERT ON notifications WHEN NEW.user_id = 2 BEGIN SELECT RAISE(ABORT, 'broken'); END`)
	if got, err := s.FireReminders(ctx); err == nil {
		t.Fatalf("fired = %+v", got)
	}
	if n, _ := s.Unread(ctx, 1); n != 0 {
		t.Fatalf("a failed run left %d notes", n)
	}
	mustExec(t, d, `DROP TRIGGER broken`)
	if got, err := s.FireReminders(ctx); err != nil || len(got) != 2 {
		t.Fatalf("next run = %+v %v", got, err)
	}
	if got, err := s.FireReminders(ctx); err != nil || len(got) != 0 {
		t.Fatalf("third run = %+v %v", got, err)
	}
}

func TestALongDowntimeSendsEveryReminderOnceInParts(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	mustExec(t, d, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 450)
		INSERT INTO reminders(user_id, page_id, due_at, created_at) SELECT 1, 'p1', i, 0 FROM n`)
	for _, want := range []int{fireAtOnce, fireAtOnce, 450 - 2*fireAtOnce, 0} {
		if got, err := s.FireReminders(ctx); err != nil || len(got) != want {
			t.Fatalf("fired %d, want %d: %v", len(got), want, err)
		}
	}
}

func TestAReminderMovedLaterWaits(t *testing.T) {
	s, _, now := newTestStore(t)
	ctx := context.Background()
	r := mustRemind(t, s, 1, Reminder{PageID: "p1", Note: "a", At: now.Add(time.Minute)})
	*now = now.Add(time.Hour)
	later, memo := now.Add(time.Hour), "b"
	if err := s.SetReminder(ctx, 2, r.ID, &later, nil); !errors.Is(err, ErrNoReminder) {
		t.Fatalf("another person changed it: %v", err)
	}
	if err := s.SetReminder(ctx, 1, r.ID, &later, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.SetReminder(ctx, 1, r.ID, nil, &memo); err != nil {
		t.Fatal(err)
	}
	if got, err := s.FireReminders(ctx); err != nil || len(got) != 0 {
		t.Fatalf("fired = %+v %v", got, err)
	}
	if list, err := s.Reminders(ctx, plan, 1); err != nil || len(list) != 1 || !list[0].At.Equal(later) || list[0].Note != "b" {
		t.Fatalf("list = %+v %v", list, err)
	}
	*now = later
	if got, err := s.FireReminders(ctx); err != nil || len(got) != 1 {
		t.Fatalf("fired = %+v %v", got, err)
	}
	later = later.Add(time.Hour)
	if err := s.SetReminder(ctx, 1, r.ID, &later, nil); !errors.Is(err, ErrNoReminder) {
		t.Errorf("a sent reminder was moved: %v", err)
	}
}

func TestRemindersBelongToOnePerson(t *testing.T) {
	s, _, now := newTestStore(t)
	ctx := context.Background()
	r := mustRemind(t, s, 1, Reminder{PageID: "p1", At: now.Add(time.Hour)})
	if list, err := s.Reminders(ctx, plan, 2); err != nil || len(list) != 0 {
		t.Errorf("another person sees %+v %v", list, err)
	}
	if err := s.DeleteReminder(ctx, 2, r.ID); !errors.Is(err, ErrNoReminder) {
		t.Errorf("another person deleted it: %v", err)
	}
	if err := s.DeleteReminder(ctx, 1, r.ID); err != nil {
		t.Error(err)
	}
	if err := s.DeleteReminder(ctx, 1, r.ID); !errors.Is(err, ErrNoReminder) {
		t.Errorf("deleted twice: %v", err)
	}
}

func TestReminderRefusals(t *testing.T) {
	s, d, now := newTestStore(t)
	ctx := context.Background()
	soon := now.Add(time.Hour)
	for name, r := range map[string]Reminder{
		"now":         {PageID: "p1", At: *now},
		"past":        {PageID: "p1", At: now.Add(-time.Second)},
		"no time":     {PageID: "p1"},
		"too far":     {PageID: "p1", At: now.AddDate(5, 0, 1)},
		"long note":   {PageID: "p1", At: soon, Note: strings.Repeat("ă", MaxReminderNote+1)},
		"bad ref":     {PageID: "p1", At: soon, Ref: "x1"},
		"not a id":    {PageID: "p1", At: soon, Ref: "c1x"},
		"no comment":  {PageID: "p1", At: soon, Ref: "c99"},
		"no thread":   {PageID: "p1", At: soon, Ref: "tnone"},
		"no document": {PageID: "p1", At: soon, Ref: "f9"},
	} {
		if _, err := s.AddReminder(ctx, plan, 1, r); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := s.AddReminder(ctx, plan, 1, Reminder{PageID: "p2", At: soon}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a page out of reach: %v", err)
	}
	ok := mustRemind(t, s, 1, Reminder{PageID: "p1", At: now.AddDate(5, 0, 0), Note: strings.Repeat("ă", MaxReminderNote)})
	for _, at := range []time.Time{now.Add(-time.Minute), now.AddDate(6, 0, 0), {}} {
		if err := s.SetReminder(ctx, 1, ok.ID, &at, nil); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("moved to %v: %v", at, err)
		}
	}
	long := strings.Repeat("a", MaxReminderNote+1)
	if err := s.SetReminder(ctx, 1, ok.ID, nil, &long); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("long note: %v", err)
	}
	mustExec(t, d, `WITH RECURSIVE n(i) AS (SELECT 2 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO reminders(user_id, page_id, due_at, created_at) SELECT 1, 'p1', 9999999999, 0 FROM n`, MaxReminders)
	if _, err := s.AddReminder(ctx, plan, 1, Reminder{PageID: "p1", At: soon}); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("over the limit: %v", err)
	}
	mustRemind(t, s, 2, Reminder{PageID: "p1", At: soon})
}

func TestALostPageLeavesOnlyTheOwnWords(t *testing.T) {
	s, d, now := newTestStore(t)
	ctx := context.Background()
	mustExec(t, d, `INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES ('p1', 'comments', 'c1', '{"uid":2,"text":"x"}', 1, 2, 0)`)
	mustRemind(t, s, 1, Reminder{PageID: "p1", Ref: "tc1", Note: "hỏi lại", At: now.Add(time.Minute)})
	mustRemind(t, s, 1, Reminder{PageID: "p1", Note: "sau", At: now.Add(time.Hour)})
	*now = now.Add(2 * time.Minute)
	fired, err := s.FireReminders(ctx)
	if err != nil || len(fired) != 1 {
		t.Fatalf("fired = %+v %v", fired, err)
	}
	none := openPages{}
	items, unread, err := s.Feed(ctx, none, namer{}, 1, 0, 10)
	if err != nil || unread != 1 || len(items) != 1 {
		t.Fatalf("feed = %+v %d %v", items, unread, err)
	}
	if it := items[0]; it.PageID != "" || it.PageTitle != "" || it.Ref != "" || it.Memo != "hỏi lại" || ReminderPhrase(it.Note) != "Lời nhắc về một trang không còn mở được" {
		t.Errorf("item = %+v", it)
	}
	it, err := s.OpenReminder(ctx, none, fired[0])
	if err != nil || it.PageID != "" || it.PageTitle != "" || it.Ref != "" || it.Memo != "hỏi lại" {
		t.Errorf("opened = %+v %v", it, err)
	}
	list, err := s.Reminders(ctx, none, 1)
	if err != nil || len(list) != 1 || !list[0].Lost || list[0].PageID != "" || list[0].PageTitle != "" || list[0].Note != "sau" {
		t.Errorf("list = %+v %v", list, err)
	}
	mustExec(t, d, `DELETE FROM pages WHERE id = 'p1'`)
	if list, err := s.Reminders(ctx, none, 1); err != nil || len(list) != 0 {
		t.Errorf("a purged page kept %+v %v", list, err)
	}
}

func TestAReminderOpensItsCommentWhileItExists(t *testing.T) {
	s, d, now := newTestStore(t)
	ctx := context.Background()
	mustExec(t, d, `INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('p2', 1, 'u', 1, 0, 0)`)
	mustExec(t, d, `INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES
		('p1', 'comments', 'root', '{"uid":2,"text":"x"}', 1, 2, 0), ('p1', 'comments', 'answer', '{"uid":2,"text":"x","parent":"root"}', 2, 2, 0),
		('p1', 'comments', 'erased', '{"uid":2,"text":"x","gone":1}', 3, 2, 0), ('p1', 'blocks', 'b1', '{}', 4, 2, 0)`)
	mustExec(t, d, `INSERT INTO page_comments(id, page_id, user_id, body, created_at) VALUES (5, 'p1', 2, 'x', 0), (6, 'p2', 2, 'x', 0)`)
	mustExec(t, d, `INSERT INTO page_guest_comments(id, page_id, name, body, created_at) VALUES (7, 'p1', 'K', 'x', 0)`)
	mustExec(t, d, `INSERT INTO attachments(id, page_id, uploader_id, name, size, content_type, created_at) VALUES
		(8, 'p1', 1, 'a.pdf', 1, 'application/pdf', 0), (9, 'p1', 1, 'a.zip', 1, 'application/zip', 0)`)
	for _, ref := range []string{"tb1", "terased", "c6", "f9"} {
		if _, err := s.AddReminder(ctx, plan, 1, Reminder{PageID: "p1", Ref: ref, At: now.Add(time.Hour)}); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s: %v", ref, err)
		}
	}
	for given, want := range map[string]string{"troot": "troot", "tanswer": "troot", "c5": "c5", "g7": "g7", "f8": "f8"} {
		if r := mustRemind(t, s, 1, Reminder{PageID: "p1", Ref: given, Note: given, At: now.Add(time.Hour)}); r.Ref != want {
			t.Errorf("%s kept as %q, want %q", given, r.Ref, want)
		}
	}
	*now = now.Add(time.Hour)
	if _, err := s.FireReminders(ctx); err != nil {
		t.Fatal(err)
	}
	refs := func() map[string]int {
		items, _, err := s.Feed(ctx, plan, namer{}, 1, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]int{}
		for _, it := range items {
			out[it.Ref]++
		}
		return out
	}
	if got := refs(); got["troot"] != 2 || got["c5"] != 1 || got["g7"] != 1 || got["f8"] != 1 {
		t.Errorf("refs = %v", got)
	}
	mustExec(t, d, `UPDATE live_records SET data = '{"uid":2,"gone":1}' WHERE id = 'root'`)
	mustExec(t, d, `DELETE FROM page_comments`)
	mustExec(t, d, `DELETE FROM page_guest_comments`)
	mustExec(t, d, `DELETE FROM attachments`)
	if got := refs(); got[""] != 5 {
		t.Errorf("refs of gone comments = %v", got)
	}
}

func TestReminderPhrases(t *testing.T) {
	for _, c := range []struct {
		n    Note
		want string
	}{
		{Note{Kind: "comment", PageID: "p"}, ""},
		{Note{Kind: KindReminder, PageID: "p"}, "Lời nhắc của bạn"},
		{Note{Kind: KindReminder, PageID: "p", Ref: "tx"}, "Lời nhắc của bạn về một bình luận"},
		{Note{Kind: KindReminder, PageID: "p", Ref: "f1"}, "Lời nhắc của bạn về một tệp đính kèm"},
		{Note{Kind: KindReminder}, "Lời nhắc về một trang không còn mở được"},
	} {
		if got := ReminderPhrase(c.n); got != c.want {
			t.Errorf("%+v = %q", c.n, got)
		}
	}
}

func TestARepeatedRequestIsTheSameReminder(t *testing.T) {
	s, d, now := newTestStore(t)
	ctx := context.Background()
	mustExec(t, d, `INSERT INTO page_comments(id, page_id, user_id, body, created_at) VALUES (5, 'p1', 1, 'x', 0)`)
	soon := now.Add(time.Hour)
	same := Reminder{PageID: "p1", Note: "gọi An", At: soon}
	first := mustRemind(t, s, 1, same)
	if again := mustRemind(t, s, 1, Reminder{PageID: "p1", Note: " gọi  An ", At: soon}); again != first {
		t.Errorf("again = %+v, first = %+v", again, first)
	}
	for _, r := range []Reminder{{PageID: "p1", Note: "gọi Bình", At: soon}, {PageID: "p1", Note: "gọi An", At: soon.Add(time.Second)}, {PageID: "p1", Note: "gọi An", At: soon, Ref: "c5"}} {
		if other := mustRemind(t, s, 1, r); other.ID == first.ID {
			t.Errorf("%+v is taken for another reminder", r)
		}
	}
	if other := mustRemind(t, s, 2, same); other.ID == first.ID {
		t.Error("another person got the same reminder")
	}
	mustExec(t, d, `WITH RECURSIVE n(i) AS (SELECT 5 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO reminders(user_id, page_id, due_at, created_at) SELECT 1, 'p1', 9999999999, i FROM n`, MaxReminders)
	if again := mustRemind(t, s, 1, same); again.ID != first.ID {
		t.Errorf("at the limit = %+v", again)
	}
	*now = soon
	if got, err := s.FireReminders(ctx); err != nil || len(got) != 4 {
		t.Errorf("fired = %+v %v", got, err)
	}
}
