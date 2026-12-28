package push

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/notify"
)

type sent struct {
	dev Device
	msg Message
}

// recSender records sends and answers with reply (nil = success).
type recSender struct {
	mu    sync.Mutex
	sent  []sent
	reply func(ctx context.Context, d Device, n int) error
}

func (r *recSender) Send(ctx context.Context, d Device, m Message) error {
	r.mu.Lock()
	r.sent = append(r.sent, sent{d, m})
	n := len(r.sent)
	r.mu.Unlock()
	if r.reply == nil {
		return nil
	}
	return r.reply(ctx, d, n)
}

func (r *recSender) calls() []sent {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]sent(nil), r.sent...)
}

func captureLog(t *testing.T) *bytes.Buffer {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := log.Writer()
	log.SetOutput(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return buf.Write(p) }))
	t.Cleanup(func() { log.SetOutput(prev) })
	return &buf
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// newWorker builds a worker over f with rec for every platform and returns the notes service feeding it.
func newWorker(t *testing.T, f fixture, rec Sender) (*Worker, *notify.Service, *[]notify.Note) {
	notes := notify.NewStore(f.d, time.Now)
	w := NewWorker(f.devices, map[string]Sender{"fcm": rec, "apns": rec, "apns_sandbox": rec}, notes, f.ps, f.store)
	w.retryDelay = time.Millisecond
	nt := notify.New(notes, f.ps, f.store)
	var got []notify.Note
	nt.OnNew(func(n []notify.Note) { got = append(got, n...) })
	return w, nt, &got
}

func TestWorkerDelivers(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	for _, d := range []Device{{Platform: "fcm", Token: "good"}, {Platform: "apns", Token: "dead"}, {Platform: "apns_sandbox", Token: "sbx"}, {Platform: "fcm", Token: "misconf"}} {
		if err := f.devices.Register(ctx, f.bob.ID, 0, d.Platform, d.Token); err != nil {
			t.Fatal(err)
		}
	}
	rec := &recSender{reply: func(_ context.Context, d Device, _ int) error {
		switch d.Token {
		case "dead":
			return fmt.Errorf("%w: apns 410 Unregistered", ErrInvalidToken)
		case "misconf":
			return fmt.Errorf("%w: fcm 403 SENDER_ID_MISMATCH", errConfig)
		}
		return nil
	}}
	logs := captureLog(t)
	w, nt, got := newWorker(t, f, rec)
	nt.PageComment(ctx, f.page.ID, f.alice, 7, "@bob secret comment text")
	if len(*got) != 1 {
		t.Fatalf("notes = %+v", *got)
	}
	w.deliver(ctx, (*got)[0])

	calls := rec.calls()
	if len(calls) != 4 {
		t.Fatalf("sends = %+v", calls)
	}
	want := Message{Title: "Kế hoạch", Body: "Alice nhắc bạn", PageID: f.page.ID, Ref: "c7", Collapse: f.page.ID, Badge: 1, Kind: "mention"}
	for _, c := range calls {
		if c.msg != want {
			t.Errorf("message = %+v, want %+v", c.msg, want)
		}
		if strings.Contains(c.msg.Title+c.msg.Body, "secret") {
			t.Errorf("push carries comment text: %+v", c.msg)
		}
	}
	// Only the row with an invalid token is gone; a config error keeps its row.
	left, _ := f.devices.ForUser(ctx, f.bob.ID)
	if len(left) != 3 || left[0].Token != "good" || left[1].Token != "sbx" || left[2].Token != "misconf" {
		t.Errorf("devices left = %+v", left)
	}
	out := logs.String()
	if !strings.Contains(out, "push: config error: fcm") || !strings.Contains(out, "SENDER_ID_MISMATCH") ||
		!strings.Contains(out, "push: removed apns device") || !strings.Contains(out, "Unregistered") {
		t.Errorf("logs = %q", out)
	}
	if strings.Contains(out, "dead") || strings.Contains(out, "misconf") {
		t.Errorf("logs leak a token: %q", out)
	}

	// No push once the recipient can no longer view the page.
	if err := f.ps.RemoveShare(ctx, f.alice, f.page.ID, f.bob.Email); err != nil {
		t.Fatal(err)
	}
	w.deliver(ctx, (*got)[0])
	if n := len(rec.calls()); n != 4 {
		t.Errorf("sent %d pushes after access was removed", n-4)
	}
}

func TestActionLine(t *testing.T) {
	for kind, want := range map[string]string{
		"mention":          "An nhắc bạn",
		"reply":            "An trả lời bình luận của bạn",
		"comment":          "An bình luận",
		"share":            "An chia sẻ trang với bạn",
		"review_request":   "An nhờ bạn duyệt trang",
		"review_decision":  "An đã phản hồi yêu cầu duyệt của bạn",
		notify.KindVersion: "An đăng phiên bản mới",
	} {
		if got := actionLine(kind, "An", "vi"); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
}

func TestWorkerActorFallsBackToEmail(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.devices.Register(ctx, f.alice.ID, 0, "fcm", "a1"); err != nil {
		t.Fatal(err)
	}
	rec := &recSender{}
	w, nt, got := newWorker(t, f, rec)
	nt.PageComment(ctx, f.page.ID, f.bob, 9, "hi")
	w.deliver(ctx, (*got)[0])
	if c := rec.calls(); len(c) != 1 || c[0].msg.Body != "bob@example.com bình luận" {
		t.Errorf("sends = %+v", c)
	}
}

func TestWorkerRetry(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.devices.Register(ctx, f.bob.ID, 0, "fcm", "secret-device-token"); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	note := notify.Note{UserID: f.bob.ID, ActorID: f.alice.ID, Kind: "share", PageID: f.page.ID}
	for _, tc := range []struct {
		name  string
		reply func(ctx context.Context, d Device, n int) error
		calls int
	}{
		{"5xx then ok", func(_ context.Context, _ Device, n int) error {
			if n == 1 {
				return errTemporary
			}
			return nil
		}, 2},
		{"timeout twice", func(ctx context.Context, _ Device, _ int) error {
			if _, ok := ctx.Deadline(); !ok {
				t.Error("send without a deadline")
			}
			<-ctx.Done()
			return ctx.Err()
		}, 2},
		{"other error", func(context.Context, Device, int) error { return errors.New("boom") }, 1},
	} {
		rec := &recSender{reply: tc.reply}
		w, _, _ := newWorker(t, f, rec)
		w.timeout = 20 * time.Millisecond
		w.deliver(ctx, note)
		if n := len(rec.calls()); n != tc.calls {
			t.Errorf("%s: %d calls, want %d", tc.name, n, tc.calls)
		}
	}
	if s := logs.String(); strings.Contains(s, "secret-device-token") || strings.Contains(strings.ToLower(s), "bearer") {
		t.Errorf("log leaks token: %s", s)
	}
	if !strings.Contains(logs.String(), "boom") {
		t.Errorf("failures not logged: %s", logs.String())
	}
}

func TestSendDoesNotBlockEmit(t *testing.T) {
	f := newFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	if err := f.devices.Register(ctx, f.bob.ID, 0, "fcm", "t1"); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	// The sender never answers until shutdown.
	rec := &recSender{reply: func(ctx context.Context, _ Device, _ int) error { <-ctx.Done(); return ctx.Err() }}
	w, nt, _ := newWorker(t, f, rec)
	w.timeout, w.queue = time.Hour, make(chan notify.Note, 256)
	nt.OnNew(w.Enqueue)
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()

	start := time.Now()
	for range 300 {
		nt.Share(ctx, f.page.ID, f.alice, f.bob.Email)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("300 emits took %v with a stuck sender", d)
	}
	if !strings.Contains(logs.String(), "queue full") {
		t.Errorf("no drop logged: %s", logs.String())
	}
	before := logs.Len()
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not stop after cancel")
	}
	if tail := logs.String()[before:]; strings.Contains(tail, "context canceled") {
		t.Errorf("shutdown logged cancellations: %s", tail)
	}
}

func TestWorkerSkipsAfterCancel(t *testing.T) {
	f := newFixture(t)
	if err := f.devices.Register(context.Background(), f.bob.ID, 0, "fcm", "t1"); err != nil {
		t.Fatal(err)
	}
	logs := captureLog(t)
	rec := &recSender{}
	w, _, _ := newWorker(t, f, rec)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	w.Enqueue([]notify.Note{{UserID: f.bob.ID, ActorID: f.alice.ID, Kind: "share", PageID: f.page.ID}})
	w.deliver(ctx, notify.Note{UserID: f.bob.ID, ActorID: f.alice.ID, Kind: "share", PageID: f.page.ID})
	w.Run(ctx)
	if n := len(rec.calls()); n != 0 {
		t.Errorf("%d sends after cancel", n)
	}
	if logs.Len() != 0 {
		t.Errorf("logged after cancel: %s", logs)
	}
}

func TestWorkerNamesGuestActor(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	if err := f.devices.Register(ctx, f.alice.ID, 0, "fcm", "a1"); err != nil {
		t.Fatal(err)
	}
	rec := &recSender{}
	w, nt, got := newWorker(t, f, rec)
	nt.GuestComment(ctx, f.page.ID, "g1")
	if len(*got) != 1 {
		t.Fatalf("notes = %+v", *got)
	}
	w.deliver(ctx, (*got)[0])
	if c := rec.calls(); len(c) != 1 || c[0].msg.Body != "Khách bình luận" {
		t.Errorf("sends = %+v", c)
	}
}
