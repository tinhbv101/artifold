// Package push delivers notifications to phones through FCM and APNs.
package push

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"log"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

// ErrInvalidToken means the provider will never deliver to this device again.
var ErrInvalidToken = errors.New("invalid device token")

// errConfig means the server's provider config is wrong (APNs topic, Firebase project); the device is fine.
var errConfig = errors.New("push config error")

// errTemporary marks a failure worth one retry (5xx).
var errTemporary = errors.New("temporary push failure")

// Message carries only actor, action and page title text; never comment content.
type Message struct {
	Title, Body, PageID, Ref, Collapse string
	// Badge is the app icon count; APNs only.
	Badge int
	Kind  string
	Round int
	Card  string
}

func (m Message) actionable() bool { return m.Round > 0 || m.Card != "" }

func quickTargets(kind, ref string) (int, string) {
	switch kind {
	case notify.KindReviewRequest:
		if s, ok := strings.CutPrefix(ref, "r"); ok {
			if n, err := strconv.Atoi(s); err == nil && n > 0 {
				return n, ""
			}
		}
	case notify.KindAssign, notify.KindDue:
		if s, ok := strings.CutPrefix(ref, "k"); ok && s != "" {
			return 0, s
		}
	}
	return 0, ""
}

type Sender interface {
	Send(ctx context.Context, d Device, m Message) error
}

const (
	queueSize = 4096
	workers   = 2
)

// Worker pushes new notes to the recipient's devices off the request path.
type Worker struct {
	devices *Store
	senders map[string]Sender // by device platform
	notes   *notify.Store
	pages   notify.Viewer
	users   notify.Namer
	queue   chan notify.Note

	timeout, retryDelay time.Duration
	onResult            func(error)
}

func NewWorker(devices *Store, senders map[string]Sender, notes *notify.Store, pages notify.Viewer, users notify.Namer) *Worker {
	return &Worker{devices: devices, senders: senders, notes: notes, pages: pages, users: users,
		queue: make(chan notify.Note, queueSize), timeout: 10 * time.Second, retryDelay: 2 * time.Second}
}

// OnResult gets every send's outcome, nil on success; dead device tokens are not reported. Call it before Run.
func (w *Worker) OnResult(f func(error)) { w.onResult = f }

// IsConfigError reports whether err comes from the server's provider settings rather than the device.
func IsConfigError(err error) bool { return errors.Is(err, errConfig) }

// Enqueue never blocks: notes that do not fit are dropped (in-app notifications still have them).
func (w *Worker) Enqueue(notes []notify.Note) {
	for _, n := range notes {
		select {
		case w.queue <- n:
		default:
			log.Printf("push: queue full, dropped note %d", n.ID)
		}
	}
}

// Run delivers queued notes until ctx ends.
func (w *Worker) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case n := <-w.queue:
					if ctx.Err() != nil {
						return
					}
					w.deliver(ctx, n)
				}
			}
		})
	}
	wg.Wait()
}

func (w *Worker) deliver(ctx context.Context, n notify.Note) {
	if ctx.Err() != nil {
		return
	}
	devs, err := w.devices.ForUser(ctx, n.UserID)
	if err != nil || len(devs) == 0 {
		if err != nil && ctx.Err() == nil {
			log.Printf("push: devices of user %d: %v", n.UserID, err)
		}
		return
	}
	m, ok, err := w.message(ctx, n)
	if err != nil && ctx.Err() == nil {
		log.Printf("push: note %d: %v", n.ID, err)
	}
	if !ok {
		return
	}
	for _, d := range devs {
		s := w.senders[d.Platform]
		if s == nil {
			continue
		}
		err := w.send(ctx, s, d, m)
		if w.onResult != nil && ctx.Err() == nil && !errors.Is(err, ErrInvalidToken) {
			w.onResult(err)
		}
		switch {
		case errors.Is(err, ErrInvalidToken):
			rerr := w.devices.remove(ctx, d)
			switch {
			case rerr == nil:
				log.Printf("push: removed %s device %d: %v", d.Platform, d.ID, err)
			case ctx.Err() == nil:
				log.Printf("push: remove device %d: %v", d.ID, rerr)
			}
		case errors.Is(err, errConfig):
			log.Printf("push: config error: %s: %v", d.Platform, err)
		case err != nil && ctx.Err() == nil:
			log.Printf("push: %s device %d: %v", d.Platform, d.ID, err)
		}
	}
}

// message builds the push for n; ok is false when the recipient can no longer view the page.
func (w *Worker) message(ctx context.Context, n notify.Note) (Message, bool, error) {
	if notify.PasskeyText(n.Kind) != "" {
		return w.passkeyMessage(ctx, n)
	}
	if n.Kind == notify.KindBulk {
		open, ok, err := notify.OpenBulk(ctx, w.pages, n)
		if err != nil || !ok {
			return Message{}, false, err
		}
		n = open
	}
	if n.Kind == notify.KindEvent {
		open, err := w.notes.EventOpen(ctx, n)
		if err != nil || !open {
			return Message{}, false, err
		}
	}
	if n.Kind == notify.KindOwner || n.Kind == notify.KindBulk || n.Kind == notify.KindEvent || n.Kind == notify.KindTimeOff || n.Kind == notify.KindGoal {
		return w.ownerMessage(ctx, n)
	}
	if n.Kind == notify.KindReminder {
		return w.reminderMessage(ctx, n)
	}
	p, err := w.pages.Access(ctx, n.UserID, n.PageID)
	if errors.Is(err, pages.ErrNotFound) {
		return Message{}, false, nil
	}
	if err != nil {
		return Message{}, false, err
	}
	recipient, err := w.users.UserByID(ctx, n.UserID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Message{}, false, err
	}
	actor, err := w.users.UserByID(ctx, n.ActorID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Message{}, false, err
	}
	name := cmp.Or(actor.Name, actor.Email)
	if n.ActorID == 0 {
		name = notify.GuestName
	}
	// Same viewable count as the in-app badge, so the icon matches the bell.
	_, unread, err := w.notes.Feed(ctx, w.pages, w.users, n.UserID, 0, 0)
	if err != nil {
		return Message{}, false, err
	}
	round, card := quickTargets(n.Kind, n.Ref)
	if p.MyRole < pages.RoleEdit {
		card = ""
	}
	title, body := Text(recipient.Lang, n, p.Title, name)
	return Message{Title: title, Body: body, PageID: n.PageID, Ref: n.Ref, Collapse: n.PageID, Badge: unread,
		Kind: n.Kind, Round: round, Card: card}, true, nil
}

func (w *Worker) passkeyMessage(ctx context.Context, n notify.Note) (Message, bool, error) {
	u, err := w.users.UserByID(ctx, n.UserID)
	if err != nil {
		return Message{}, false, err
	}
	_, unread, err := w.notes.Feed(ctx, w.pages, w.users, n.UserID, 0, 0)
	if err != nil {
		return Message{}, false, err
	}
	title, body := Text(u.Lang, n, "", "")
	return Message{Title: title, Body: body, Ref: n.Ref, Collapse: n.Kind, Badge: unread, Kind: n.Kind}, true, nil
}

func (w *Worker) ownerMessage(ctx context.Context, n notify.Note) (Message, bool, error) {
	u, err := w.users.UserByID(ctx, n.UserID)
	if err != nil {
		return Message{}, false, err
	}
	actor, err := w.users.UserByID(ctx, n.ActorID)
	if err != nil {
		return Message{}, false, err
	}
	_, unread, err := w.notes.Feed(ctx, w.pages, w.users, n.UserID, 0, 0)
	if err != nil {
		return Message{}, false, err
	}
	name, collapse := cmp.Or(actor.Name, actor.Email), cmp.Or(n.PageID, n.Kind)
	if n.Kind == notify.KindEvent {
		collapse += "-" + strconv.FormatInt(n.ID, 10)
	}
	return Message{Title: "Artifold", Body: cmp.Or(notify.OwnerText(u.Lang, n, name), notify.BulkText(u.Lang, n, name), notify.EventText(u.Lang, n, name), notify.TimeOffText(u.Lang, n, name), notify.GoalText(u.Lang, n)), PageID: n.PageID, Ref: "p",
		Collapse: collapse, Badge: unread, Kind: notify.KindAutomation}, true, nil
}

func (w *Worker) reminderMessage(ctx context.Context, n notify.Note) (Message, bool, error) {
	u, err := w.users.UserByID(ctx, n.UserID)
	if err != nil {
		return Message{}, false, err
	}
	it, err := w.notes.OpenReminder(ctx, w.pages, n)
	if err != nil {
		return Message{}, false, err
	}
	_, unread, err := w.notes.Feed(ctx, w.pages, w.users, n.UserID, 0, 0)
	if err != nil {
		return Message{}, false, err
	}
	ref := "a"
	if it.PageID == "" {
		ref = "p"
	}
	title, body := Text(u.Lang, it.Note, it.PageTitle, "")
	return Message{Title: title, Body: body, PageID: it.PageID, Ref: ref, Collapse: "reminder-" + strconv.FormatInt(n.ID, 10),
		Badge: unread, Kind: notify.KindAutomation}, true, nil
}

// Text is all that a notification outside the app may say: the page title, who acted and what they did, never page content.
func Text(lang string, n notify.Note, page, actor string) (title, body string) {
	if text := notify.PasskeyText(n.Kind); text != "" {
		return "Artifold", i18n.Phrase(lang, text, n.Ref)
	}
	if text := notify.ReminderPhrase(n); text != "" {
		return cmp.Or(page, "Artifold"), i18n.Phrase(lang, text)
	}
	if n.ActorID == 0 {
		actor = i18n.Phrase(lang, actor)
	}
	if text := notify.ApprovalText(n.Kind, n.Ref); text != "" {
		return page, i18n.Phrase(lang, text, actor)
	}
	return cmp.Or(page, "Artifold"), actionLine(n.Kind, actor, lang)
}

func actionLine(kind, name, lang string) string {
	return i18n.Phrase(lang, actionText(kind), name)
}

func actionText(kind string) string {
	switch kind {
	case notify.KindAutomation:
		return "Thông báo tự động"
	case notify.KindRetention:
		return "Trang sắp được chuyển vào thùng rác"
	case "mention":
		return "{0} nhắc bạn"
	case "reply":
		return "{0} trả lời bình luận của bạn"
	case "share":
		return "{0} chia sẻ trang với bạn"
	case notify.KindReviewRequest:
		return "{0} nhờ bạn duyệt trang"
	case notify.KindReviewDecision:
		return "{0} đã phản hồi yêu cầu duyệt của bạn"
	case notify.KindAssign:
		return "{0} giao việc cho bạn"
	case notify.KindDue:
		return "Một việc của bạn sắp đến hạn"
	case notify.KindSuggest:
		return "{0} đề xuất sửa tài liệu"
	case notify.KindVersion:
		return "{0} đăng phiên bản mới"
	case notify.KindAudience:
		return "{0} cho thêm người xem trang của bạn, qua trang cha"
	}
	return "{0} bình luận"
}

// send tries once more after retryDelay when the first attempt hit a 5xx or timed out.
func (w *Worker) send(ctx context.Context, s Sender, d Device, m Message) error {
	err := w.attempt(ctx, s, d, m)
	if !errors.Is(err, errTemporary) && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	select {
	case <-ctx.Done():
		return err
	case <-time.After(w.retryDelay):
	}
	return w.attempt(ctx, s, d, m)
}

func (w *Worker) attempt(ctx context.Context, s Sender, d Device, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	return s.Send(ctx, d, m)
}

// transportErr drops the request URL, which holds the APNs device token.
func transportErr(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err
	}
	return err
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
