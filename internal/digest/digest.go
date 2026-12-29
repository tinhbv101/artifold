// Package digest emails members a daily or weekly summary of what waits for them, over SMTP.
package digest

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/mail"
	"sync"
	"sync/atomic"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

const (
	Off    = "off"
	Daily  = "daily"
	Weekly = "weekly"

	sendHour     = 8
	alertAfter   = 3
	DefaultDelay = 500 * time.Millisecond
)

// Pages is satisfied by *pages.Service.
type Pages interface {
	notify.Viewer
	LivePageIDs(ctx context.Context, kind string) ([]string, error)
}

// Users is satisfied by *auth.Store.
type Users interface {
	notify.Namer
	Admit(ctx context.Context, email string) (member, guest bool, err error)
}

// Sender delivers one encoded message; *SMTP is the real one.
type Sender interface {
	Send(ctx context.Context, to string, msg []byte) error
}

// Options wire a Service; a nil Sender keeps the settings working but sends nothing.
type Options struct {
	DB       *sql.DB
	Pages    Pages
	Users    Users
	Notes    *notify.Store
	Snapshot func(ctx context.Context, pageID string) (int64, []live.Record, error)
	// DocTasks lists the open tasks of documents due from one day through another, both as YYYY-MM-DD. nil: none.
	DocTasks  func(ctx context.Context, from, to string) ([]doc.DueTask, error)
	Sender    Sender
	From      string
	AppOrigin string
	Key       []byte
	Delay     time.Duration
	OnResult  func(error)
	Alert     func(kind, text string) bool
}

type Service struct {
	o       Options
	failed  int
	running atomic.Bool
	wg      sync.WaitGroup
}

// Start runs one digest pass in its own goroutine, so a slow relay never holds up maintenance; it reports false while a pass is still running.
func (s *Service) Start(ctx context.Context, now time.Time) bool {
	if !s.Enabled() || ctx.Err() != nil || !s.running.CompareAndSwap(false, true) {
		return false
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer s.running.Store(false)
		defer func() {
			if p := recover(); p != nil {
				log.Printf("digest: panic: %v", p)
			}
		}()
		s.Run(ctx, now)
	}()
	return true
}

// Wait blocks until a pass started by Start has ended.
func (s *Service) Wait() {
	if s != nil {
		s.wg.Wait()
	}
}

func New(o Options) *Service { return &Service{o: o} }

// Enabled reports whether an SMTP relay is configured.
func (s *Service) Enabled() bool { return s != nil && s.o.Sender != nil }

// periodKey names the period now falls in, or "" before its first 08:00.
func periodKey(now time.Time, freq string) string {
	y, m, d := now.Date()
	start := time.Date(y, m, d, sendHour, 0, 0, 0, now.Location())
	switch freq {
	case Daily:
		if now.Before(start) {
			return ""
		}
		return "d:" + start.Format("2006-01-02")
	case Weekly:
		back := (int(now.Weekday()) + 6) % 7
		monday := time.Date(y, m, d-back, sendHour, 0, 0, 0, now.Location())
		if now.Before(monday) {
			return ""
		}
		return "w:" + monday.Format("2006-01-02")
	}
	return ""
}

// Freq is the user's digest frequency; Off when never set.
func (s *Service) Freq(ctx context.Context, uid int64) (string, error) {
	f := Off
	err := s.o.DB.QueryRowContext(ctx, `SELECT freq FROM digest_settings WHERE user_id = ?`, uid).Scan(&f)
	if errors.Is(err, sql.ErrNoRows) {
		return Off, nil
	}
	return f, err
}

// SetFreq changes the frequency; switching on after today's (or this week's) 08:00 starts with the next period.
func (s *Service) SetFreq(ctx context.Context, uid int64, freq string, now time.Time) error {
	if freq != Off && freq != Daily && freq != Weekly {
		return fmt.Errorf("%w: tần suất không hợp lệ", pages.ErrInvalid)
	}
	_, err := s.o.DB.ExecContext(ctx, `INSERT INTO digest_settings(user_id, freq, period, sent_at) VALUES (?1, ?2, ?3, ?4)
		ON CONFLICT(user_id) DO UPDATE SET freq = excluded.freq,
			period = CASE WHEN digest_settings.freq = excluded.freq THEN digest_settings.period ELSE excluded.period END,
			sent_at = CASE WHEN digest_settings.freq = 'off' THEN excluded.sent_at ELSE digest_settings.sent_at END`,
		uid, freq, periodKey(now, freq), now.Unix())
	return err
}

// Unsubscribe turns the digest off for the user a valid token names.
func (s *Service) Unsubscribe(ctx context.Context, token string, now time.Time) error {
	uid, err := VerifyUnsubscribe(s.o.Key, token, now)
	if err != nil {
		return err
	}
	_, err = s.o.DB.ExecContext(ctx, `UPDATE digest_settings SET freq = 'off' WHERE user_id = ?`, uid)
	return err
}

type subscriber struct {
	id                int64
	email, name, freq string
	lang              string
	period            string
	sentAt            time.Time
}

func (s *Service) due(ctx context.Context, now time.Time) ([]subscriber, error) {
	rows, err := s.o.DB.QueryContext(ctx, `SELECT u.id, u.email, u.name, u.lang, d.freq, d.period, d.sent_at
		FROM digest_settings d JOIN users u ON u.id = d.user_id WHERE d.freq != 'off' ORDER BY u.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []subscriber
	for rows.Next() {
		var sub subscriber
		var sentAt int64
		if err := rows.Scan(&sub.id, &sub.email, &sub.name, &sub.lang, &sub.freq, &sub.period, &sentAt); err != nil {
			return nil, err
		}
		sub.sentAt = time.Unix(sentAt, 0)
		if key := periodKey(now, sub.freq); key != "" && key != sub.period {
			sub.period = key
			out = append(out, sub)
		}
	}
	return out, rows.Err()
}

func (s *Service) admitted(ctx context.Context, subs []subscriber) ([]subscriber, error) {
	var out []subscriber
	for _, sub := range subs {
		member, guest, err := s.o.Users.Admit(ctx, sub.email)
		if err != nil {
			return nil, err
		}
		if member || guest {
			out = append(out, sub)
		}
	}
	return out, nil
}

func (s *Service) markDone(ctx context.Context, sub subscriber, sentAt time.Time) error {
	_, err := s.o.DB.ExecContext(ctx, `UPDATE digest_settings SET period = ?, sent_at = ? WHERE user_id = ? AND freq = ?`,
		sub.period, sentAt.Unix(), sub.id, sub.freq)
	return err
}

// Run sends every digest that is due at now, at most one per user per period, pausing Delay between messages.
func (s *Service) Run(ctx context.Context, now time.Time) {
	if !s.Enabled() {
		return
	}
	subs, err := s.due(ctx, now)
	if err == nil {
		subs, err = s.admitted(ctx, subs)
	}
	if err != nil {
		log.Printf("digest: list subscribers: %v", err)
		return
	}
	if len(subs) == 0 {
		return
	}
	work := s.loadWork(ctx, now)
	first := true
	for _, sub := range subs {
		c, err := s.content(ctx, sub, now, work)
		if err != nil {
			log.Printf("digest: user %d: %v", sub.id, err)
			continue
		}
		if c.empty() {
			if err := s.markDone(ctx, sub, sub.sentAt); err != nil {
				log.Printf("digest: user %d: %v", sub.id, err)
			}
			continue
		}
		if !first && !s.wait(ctx) {
			return
		}
		first = false
		s.result(s.send(ctx, sub, c, now))
		if ctx.Err() != nil || s.failed >= alertAfter {
			return
		}
	}
}

func (s *Service) wait(ctx context.Context) bool {
	if s.o.Delay <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-time.After(s.o.Delay):
		return true
	}
}

func (s *Service) send(ctx context.Context, sub subscriber, c Content, now time.Time) error {
	period, subject := "hôm nay", "Tóm tắt hoạt động hôm nay trên Artifold"
	if sub.freq == Weekly {
		period, subject = "tuần này", "Tóm tắt hoạt động tuần này trên Artifold"
	}
	c.Period, c.Lang, subject = i18n.Phrase(sub.lang, period), sub.lang, i18n.Phrase(sub.lang, subject)
	m := Mail{From: s.o.From, To: mail.Address{Name: sub.name, Address: sub.email}, Subject: subject, Date: now,
		Unsub: s.o.AppOrigin + "/digest/unsubscribe/" + UnsubscribeToken(s.o.Key, sub.id, now), Content: c}
	raw, err := m.Build()
	if err != nil {
		return err
	}
	if err := s.o.Sender.Send(ctx, sub.email, raw); err != nil {
		return err
	}
	if err := s.markDone(ctx, sub, now); err != nil {
		log.Printf("digest: user %d sent but not recorded: %v", sub.id, err)
	}
	return nil
}

func (s *Service) result(err error) {
	if s.o.OnResult != nil {
		s.o.OnResult(err)
	}
	if err == nil {
		s.failed = 0
		return
	}
	log.Printf("digest: send failed: %v", err)
	s.failed++
	if s.failed >= alertAfter && s.o.Alert != nil {
		s.o.Alert("digest", fmt.Sprintf("%d email tóm tắt gửi thất bại liên tiếp; kiểm tra cấu hình SMTP", s.failed))
	}
}
