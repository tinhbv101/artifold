package digest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

var ict = time.FixedZone("ICT", 7*3600)

func at(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, ict) }

type sent struct {
	to  string
	msg []byte
}

type fakeSender struct {
	err      error
	sent     []sent
	attempts int
}

func (f *fakeSender) Send(_ context.Context, to string, msg []byte) error {
	f.attempts++
	if f.err != nil {
		return f.err
	}
	f.sent = append(f.sent, sent{to, msg})
	return nil
}

type env struct {
	svc    *Service
	sender *fakeSender
	ps     *pages.Service
	users  *auth.Store
	notes  *notify.Store
	boards map[string][]live.Record
	alerts []string
	errs   []error
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	d, err := db.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	users := auth.NewStore(d, "admin@example.test", time.Hour, time.Now)
	ps := pages.NewService(d, users, filepath.Join(dir, "data"), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxFiles: 20},
		live.Markers([]live.Kind{tasks.Kind}), time.Now)
	e := &env{sender: &fakeSender{}, ps: ps, users: users, notes: notify.NewStore(d, time.Now), boards: map[string][]live.Record{}}
	e.svc = New(Options{
		DB: d, Pages: ps, Users: users, Notes: e.notes, Sender: e.sender,
		Snapshot: func(_ context.Context, id string) (int64, []live.Record, error) { return 1, e.boards[id], nil },
		From:     "Artifold <digest@example.test>", AppOrigin: "https://app.example.test", Key: testKey,
		OnResult: func(err error) { e.errs = append(e.errs, err) },
		Alert:    func(kind, text string) bool { e.alerts = append(e.alerts, kind+": "+text); return true },
	})
	return e
}

func (e *env) user(t *testing.T, email, name string) auth.User {
	t.Helper()
	ctx := context.Background()
	if err := e.users.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := e.users.UpsertUser(ctx, email, name, "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (e *env) page(t *testing.T, owner auth.User, title, html string) pages.Page {
	t.Helper()
	p, err := e.ps.Create(context.Background(), owner, title, []pages.File{{Path: "index.html", Data: []byte(html)}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func (e *env) note(t *testing.T, n notify.Note) {
	t.Helper()
	if _, err := e.notes.Insert(context.Background(), []notify.Note{n}); err != nil {
		t.Fatal(err)
	}
}

func (e *env) setFreq(t *testing.T, uid int64, f string, now time.Time) {
	t.Helper()
	if err := e.svc.SetFreq(context.Background(), uid, f, now); err != nil {
		t.Fatal(err)
	}
}

func (e *env) run(now time.Time) { e.svc.Run(context.Background(), now) }

func textPart(t *testing.T, raw []byte) (mail.Header, string) {
	t.Helper()
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := multipart.NewReader(msg.Body, params["boundary"]).NextPart()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(p)
	if err != nil {
		t.Fatal(err)
	}
	return msg.Header, string(b)
}

func TestDailyDigestOncePerDayAfterEight(t *testing.T) {
	e := newEnv(t)
	owner, an := e.user(t, "owner@example.test", "Chủ"), e.user(t, "an@example.test", "An")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	if err := e.ps.SetShare(context.Background(), owner, p.ID, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.setFreq(t, an.ID, Daily, at(18, 7, 0))
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "mention", PageID: p.ID})
	e.run(at(18, 7, 30))
	if len(e.sender.sent) != 0 {
		t.Fatal("sent before 08:00")
	}
	e.run(at(18, 8, 10))
	e.run(at(18, 9, 10))
	e.run(at(18, 23, 59))
	if len(e.sender.sent) != 1 {
		t.Fatalf("sent %d times on one day", len(e.sender.sent))
	}
	if e.sender.sent[0].to != "an@example.test" {
		t.Errorf("to = %q", e.sender.sent[0].to)
	}
	e.run(at(19, 6, 0))
	if len(e.sender.sent) != 1 {
		t.Fatal("sent before 08:00 the next day")
	}
	e.run(at(19, 8, 0))
	if len(e.sender.sent) != 2 {
		t.Fatalf("next day sent %d", len(e.sender.sent))
	}
}

func TestEnablingLateWaitsForNextPeriod(t *testing.T) {
	e := newEnv(t)
	owner, an := e.user(t, "owner@example.test", ""), e.user(t, "an@example.test", "")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	if err := e.ps.SetShare(context.Background(), owner, p.ID, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "comment", PageID: p.ID})
	e.setFreq(t, an.ID, Daily, at(18, 15, 0))
	e.setFreq(t, an.ID, Daily, at(18, 16, 0))
	e.run(at(18, 16, 0))
	if len(e.sender.sent) != 0 {
		t.Fatal("enabling at 15:00 sent the same day")
	}
	e.run(at(19, 8, 30))
	if len(e.sender.sent) != 1 {
		t.Fatalf("sent %d", len(e.sender.sent))
	}
}

func TestWeeklyDigestOnMonday(t *testing.T) {
	e := newEnv(t)
	owner, an := e.user(t, "owner@example.test", ""), e.user(t, "an@example.test", "")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	if err := e.ps.SetShare(context.Background(), owner, p.ID, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "comment", PageID: p.ID})
	e.setFreq(t, an.ID, Weekly, at(15, 10, 0))
	for _, now := range []time.Time{at(16, 9, 0), at(19, 9, 0), at(20, 23, 0), at(21, 7, 59)} {
		e.run(now)
	}
	if len(e.sender.sent) != 0 {
		t.Fatalf("weekly sent %d times before Monday 08:00", len(e.sender.sent))
	}
	for _, now := range []time.Time{at(21, 8, 5), at(21, 12, 0), at(22, 8, 5), at(27, 9, 0)} {
		e.run(now)
	}
	if len(e.sender.sent) != 1 {
		t.Fatalf("weekly sent %d times in the week of Monday 21", len(e.sender.sent))
	}
	h, _ := textPart(t, e.sender.sent[0].msg)
	if s, _ := new(mime.WordDecoder).DecodeHeader(h.Get("Subject")); !strings.Contains(s, "tuần này") {
		t.Errorf("subject %q", s)
	}
}

func TestQuietWhenEmptyAndOff(t *testing.T) {
	e := newEnv(t)
	owner, an, off := e.user(t, "owner@example.test", ""), e.user(t, "an@example.test", ""), e.user(t, "off@example.test", "")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	e.note(t, notify.Note{UserID: off.ID, ActorID: owner.ID, Kind: "share", PageID: p.ID})
	e.setFreq(t, an.ID, Daily, at(18, 7, 0))
	e.setFreq(t, off.ID, Daily, at(18, 7, 0))
	e.setFreq(t, off.ID, Off, at(18, 7, 0))
	e.run(at(18, 8, 0))
	if len(e.sender.sent) != 0 || len(e.errs) != 0 {
		t.Fatalf("sent %d, results %v", len(e.sender.sent), e.errs)
	}
}

func TestContentSectionsAndAccessRecheck(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, an, bob := e.user(t, "owner@example.test", "Chủ"), e.user(t, "an@example.test", "An"), e.user(t, "bob@example.test", "Bob")
	shared := e.page(t, owner, "Trang chia sẻ", "<p>x</p>")
	lost := e.page(t, owner, "Trang đã thu hồi", "<p>x</p>")
	board := e.page(t, owner, "Bảng dự án", `<script src="_rt/tasks@1.js"></script>`)
	hidden := e.page(t, owner, "Bảng bí mật", `<script src="_rt/tasks@1.js"></script>`)
	review := e.page(t, owner, "Đề xuất", "<p>x</p>")
	trashed := e.page(t, owner, "Đề xuất cũ", "<p>x</p>")
	for _, p := range []pages.Page{shared, lost, board, review, trashed} {
		if err := e.ps.SetShare(ctx, owner, p.ID, an.Email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []pages.Page{review, trashed} {
		if _, err := e.ps.RequestReview(ctx, owner, p.ID, []string{an.Email}, "xem giúp"); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.ps.Delete(ctx, owner, trashed.ID); err != nil {
		t.Fatal(err)
	}
	card := func(id, title, due string, who ...int64) live.Record {
		ids := make([]string, len(who))
		for i, w := range who {
			ids[i] = strconv.FormatInt(w, 10)
		}
		return live.Record{Coll: "cards", ID: id, Data: []byte(`{"column":"c1","at":"a0","title":"` + title + `","due":"` + due + `","assignees":[` + strings.Join(ids, ",") + `]}`)}
	}
	col := live.Record{Coll: "columns", ID: "c1", Data: []byte(`{"at":"a0","title":"Cần làm"}`)}
	e.boards[board.ID] = []live.Record{col,
		card("k1", "Viết báo cáo", "2026-12-21", an.ID),
		card("k2", "Việc xa", "2026-12-30", an.ID),
		card("k3", "Việc của Bob", "2026-12-20", bob.ID),
		card("k4", "Việc trễ", "2026-12-17", an.ID),
		card("k7", "Việc trễ quá lâu", "2026-11-17", an.ID),
		card("k5", "Hạn hôm nay", "2026-12-18", an.ID),
		{Coll: "columns", ID: "c9", Data: []byte(`{"at":"a9","title":"Xong"}`)},
		{Coll: "cards", ID: "k6", Data: []byte(`{"column":"c9","at":"a0","title":"Đã làm xong","due":"2026-12-19","assignees":[` + strconv.FormatInt(an.ID, 10) + `]}`)},
	}
	e.boards[hidden.ID] = []live.Record{col, card("k1", "Việc mật", "2026-12-19", an.ID)}
	e.note(t, notify.Note{UserID: an.ID, ActorID: bob.ID, Kind: "mention", PageID: shared.ID})
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "comment", PageID: lost.ID})
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "share", PageID: shared.ID})
	if err := e.ps.RemoveShare(ctx, owner, lost.ID, an.Email); err != nil {
		t.Fatal(err)
	}
	e.setFreq(t, an.ID, Daily, at(18, 7, 0))
	e.run(at(18, 8, 0))
	if len(e.sender.sent) != 1 {
		t.Fatalf("sent %d", len(e.sender.sent))
	}
	h, text := textPart(t, e.sender.sent[0].msg)
	want := []string{
		"Chào An",
		"Bob nhắc bạn trong “Trang chia sẻ”", "https://app.example.test/a/" + shared.ID,
		"Chủ chia sẻ “Trang chia sẻ” với bạn",
		"“Viết báo cáo” (hạn 21/12) trong “Bảng dự án”", "https://app.example.test/a/" + board.ID + "#card=k1",
		"“Hạn hôm nay” (hạn 18/12)",
		"Việc đã quá hạn", "“Việc trễ” (hạn 17/12) trong “Bảng dự án”",
		"“Đề xuất” – Chủ nhờ bạn duyệt", "https://app.example.test/a/" + review.ID + "#review",
	}
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("text lacks %q:\n%s", w, text)
		}
	}
	for _, bad := range []string{"Đã làm xong", "Trang đã thu hồi", "Việc xa", "Việc của Bob", "Việc trễ quá lâu", "Việc mật", "Bảng bí mật", "Đề xuất cũ", "xem giúp"} {
		if strings.Contains(text, bad) {
			t.Errorf("text has %q:\n%s", bad, text)
		}
	}
	tok := strings.TrimSuffix(strings.TrimPrefix(h.Get("List-Unsubscribe"), "<https://app.example.test/digest/unsubscribe/"), ">")
	if uid, err := VerifyUnsubscribe(testKey, tok, at(18, 8, 0)); err != nil || uid != an.ID {
		t.Errorf("unsubscribe token %q: %d %v", tok, uid, err)
	}
}

func TestFailuresRetryAndAlert(t *testing.T) {
	e := newEnv(t)
	owner, an := e.user(t, "owner@example.test", ""), e.user(t, "an@example.test", "")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	if err := e.ps.SetShare(context.Background(), owner, p.ID, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "comment", PageID: p.ID})
	e.setFreq(t, an.ID, Daily, at(18, 7, 0))
	e.sender.err = errors.New("relay down")
	e.run(at(18, 8, 0))
	e.run(at(18, 9, 0))
	if len(e.alerts) != 0 {
		t.Fatalf("alerted after 2 failures: %v", e.alerts)
	}
	e.run(at(18, 10, 0))
	if len(e.alerts) != 1 || !strings.HasPrefix(e.alerts[0], "digest: ") {
		t.Fatalf("alerts = %v", e.alerts)
	}
	if len(e.errs) != 3 || e.errs[0] == nil {
		t.Fatalf("results = %v", e.errs)
	}
	e.sender.err = nil
	e.run(at(18, 11, 0))
	if len(e.sender.sent) != 1 || e.errs[3] != nil {
		t.Fatalf("retry sent %d, results %v", len(e.sender.sent), e.errs)
	}
}

func TestUnsubscribeTurnsDigestOff(t *testing.T) {
	e := newEnv(t)
	an := e.user(t, "an@example.test", "")
	e.setFreq(t, an.ID, Weekly, at(18, 7, 0))
	if err := e.svc.Unsubscribe(context.Background(), "1.2.x", at(18, 9, 0)); !errors.Is(err, ErrBadToken) {
		t.Fatalf("bad token: %v", err)
	}
	if err := e.svc.Unsubscribe(context.Background(), UnsubscribeToken(testKey, an.ID, at(18, 8, 0)), at(18, 9, 0)); err != nil {
		t.Fatal(err)
	}
	if f, err := e.svc.Freq(context.Background(), an.ID); err != nil || f != Off {
		t.Fatalf("freq = %q, %v", f, err)
	}
	if err := e.svc.SetFreq(context.Background(), an.ID, "hourly", at(18, 9, 0)); err == nil {
		t.Fatal("unknown frequency accepted")
	}
}

func TestDeadRelayStopsTheRun(t *testing.T) {
	e := newEnv(t)
	owner := e.user(t, "owner@example.test", "")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	for i := range 5 {
		u := e.user(t, "u"+strconv.Itoa(i)+"@example.test", "")
		if err := e.ps.SetShare(context.Background(), owner, p.ID, u.Email, pages.RoleView); err != nil {
			t.Fatal(err)
		}
		e.note(t, notify.Note{UserID: u.ID, ActorID: owner.ID, Kind: "comment", PageID: p.ID})
		e.setFreq(t, u.ID, Daily, at(18, 7, 0))
	}
	e.sender.err = errors.New("relay down")
	e.run(at(18, 8, 0))
	if e.sender.attempts != alertAfter {
		t.Fatalf("attempts = %d, want %d", e.sender.attempts, alertAfter)
	}
	e.run(at(18, 9, 0))
	if e.sender.attempts != alertAfter+1 {
		t.Fatalf("attempts after next run = %d", e.sender.attempts)
	}
	e.sender.err = nil
	e.run(at(18, 10, 0))
	if len(e.sender.sent) != 5 {
		t.Fatalf("sent %d after recovery", len(e.sender.sent))
	}
}

func TestNotesSkipKindsShownElsewhere(t *testing.T) {
	e := newEnv(t)
	owner, an := e.user(t, "owner@example.test", "Chủ"), e.user(t, "an@example.test", "")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	if err := e.ps.SetShare(context.Background(), owner, p.ID, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "review_request", PageID: p.ID, Ref: "r1"})
	e.note(t, notify.Note{UserID: an.ID, Kind: notify.KindDue, PageID: p.ID, Ref: "kk1"})
	e.setFreq(t, an.ID, Daily, at(18, 7, 0))
	e.run(at(18, 8, 0))
	if len(e.sender.sent) != 0 {
		_, text := textPart(t, e.sender.sent[0].msg)
		t.Fatalf("sent a digest of notes already covered by live sections:\n%s", text)
	}
}

type slowSender struct {
	fakeSender
	release chan struct{}
}

func (s *slowSender) Send(ctx context.Context, to string, msg []byte) error {
	<-s.release
	return s.fakeSender.Send(ctx, to, msg)
}

func TestStartRunsInTheBackgroundOnlyOnce(t *testing.T) {
	e := newEnv(t)
	slow := &slowSender{release: make(chan struct{})}
	e.svc.o.Sender = slow
	owner, an := e.user(t, "owner@example.test", "Chủ"), e.user(t, "an@example.test", "An")
	p := e.page(t, owner, "Kế hoạch", "<p>x</p>")
	if err := e.ps.SetShare(context.Background(), owner, p.ID, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.setFreq(t, an.ID, Daily, at(18, 7, 0))
	e.note(t, notify.Note{UserID: an.ID, ActorID: owner.ID, Kind: "mention", PageID: p.ID})
	if !e.svc.Start(context.Background(), at(18, 8, 10)) {
		t.Fatal("first start refused")
	}
	if e.svc.Start(context.Background(), at(18, 9, 10)) {
		t.Fatal("a second run started while the first is still sending")
	}
	close(slow.release)
	e.svc.Wait()
	if len(slow.sent) != 1 {
		t.Fatalf("sent %d", len(slow.sent))
	}
	if !e.svc.Start(context.Background(), at(18, 10, 10)) {
		t.Fatal("start refused after the run ended")
	}
	e.svc.Wait()
}

func TestNoteLineVersion(t *testing.T) {
	text, fragment := noteLine(notify.Item{Note: notify.Note{Kind: notify.KindVersion, Ref: "v4"}, PageTitle: "Kế hoạch", ActorName: "An"}, "vi")
	if text != "An đăng phiên bản mới của “Kế hoạch”" || fragment != "" {
		t.Errorf("noteLine = %q, %q", text, fragment)
	}
}
