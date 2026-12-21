// Package webhooks runs incoming secret-URL hooks that append sheet rows or create task cards, and outgoing
// signed event deliveries to subscribers' https endpoints.
package webhooks

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/ai"
	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const (
	TargetSheet = "sheet"
	TargetTasks = "tasks"

	maxLog             = 100
	maxIncomingPerUser = 50
	maxOutgoingPerUser = 20
	maxNameRunes       = 100
	ipPerMinute        = 120
	tokenPerMinute     = 60
	queueSize          = 1000
	workers            = 4
	attempts           = 3
	sendTimeout        = 10 * time.Second
)

// Sealer encrypts outgoing signing secrets at rest, bound to the subscription owner.
type Sealer interface {
	Seal(user int64, plain []byte) ([]byte, error)
	Open(user int64, sealed []byte) ([]byte, error)
}

type Deps struct {
	DB    *sql.DB
	Pages *pages.Service
	Live  *live.Server
	Users *auth.Store
	// Sealer keeps outgoing secrets; Guard checks outgoing URLs, and dials when Client is nil.
	Sealer    Sealer
	Guard     ai.Guard
	Client    *http.Client
	AppOrigin string
	Now       func() time.Time
	// After runs f once d has passed, without holding a worker; nil uses time.AfterFunc.
	After func(d time.Duration, f func())
}

type Service struct {
	d               Deps
	perIP, perToken *ratelimit.Limiter
	queue           chan events.Event
	backoff         []time.Duration
	dropped         func()
	sched           *scheduler
}

func New(d Deps) *Service {
	if d.Client == nil {
		d.Client = d.Guard.Client(sendTimeout)
	}
	if d.After == nil {
		d.After = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
	}
	return &Service{d: d, perIP: ratelimit.New(ipPerMinute, time.Minute, d.Now), perToken: ratelimit.New(tokenPerMinute, time.Minute, d.Now),
		queue: make(chan events.Event, queueSize), backoff: []time.Duration{2 * time.Second, 10 * time.Second}, dropped: func() { log.Print("webhooks: queue full, dropped an event") },
		sched: newScheduler()}
}

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", pages.ErrInvalid, fmt.Sprintf(format, a...))
}

// Incoming is a secret-URL hook; its token is only ever returned by CreateIncoming and RotateIncoming.
type Incoming struct {
	ID        int64     `json:"id"`
	PageID    string    `json:"page_id"`
	PageTitle string    `json:"page_title"`
	Name      string    `json:"name"`
	Target    string    `json:"target"`
	Mapping   Mapping   `json:"mapping"`
	Paused    string    `json:"paused,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

// Delivery is one logged request: an incoming call or an outgoing event after its last attempt.
type Delivery struct {
	At       time.Time `json:"at"`
	Event    string    `json:"event"`
	Status   int       `json:"status"`
	OK       bool      `json:"ok"`
	Attempts int       `json:"attempts"`
	Detail   string    `json:"detail"`
}

func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n == 0 || n > maxNameRunes {
		return "", invalid("tên dài 1–%d ký tự", maxNameRunes)
	}
	return name, nil
}

func targetOf(kind string) string {
	switch kind {
	case sheet.Kind.Name:
		return TargetSheet
	case tasks.Kind.Name:
		return TargetTasks
	}
	return ""
}

// editable reports why uid cannot write hooks into pageID, or "" when it can.
func (s *Service) editable(ctx context.Context, uid int64, pageID, target string) (pages.Page, string, error) {
	p, err := s.d.Pages.Access(ctx, uid, pageID)
	if errors.Is(err, pages.ErrNotFound) {
		return p, "Người tạo không còn xem được trang đích", nil
	}
	if err != nil {
		return p, "", err
	}
	switch {
	case p.MyRole < pages.RoleEdit:
		return p, "Người tạo không còn quyền sửa trang đích", nil
	case targetOf(p.LiveKind) == "" || (target != "" && targetOf(p.LiveKind) != target):
		return p, "Trang đích không còn là bảng tính hoặc bảng việc", nil
	}
	return p, "", nil
}

// CreateIncoming adds a hook on a sheet or task board u can edit and returns its secret token once.
func (s *Service) CreateIncoming(ctx context.Context, u auth.User, pageID, name string, m Mapping) (Incoming, string, error) {
	name, err := cleanName(name)
	if err != nil {
		return Incoming{}, "", err
	}
	p, why, err := s.editable(ctx, u.ID, pageID, "")
	if err != nil {
		return Incoming{}, "", err
	}
	if why != "" {
		return Incoming{}, "", pages.ErrNotFound
	}
	target := targetOf(p.LiveKind)
	if m, err = validMapping(target, m); err != nil {
		return Incoming{}, "", fmt.Errorf("%w: %v", pages.ErrInvalid, err)
	}
	var n int
	if err := s.d.DB.QueryRowContext(ctx, `SELECT count(*) FROM webhooks_in WHERE owner_id = ?`, u.ID).Scan(&n); err != nil {
		return Incoming{}, "", err
	}
	if n >= maxIncomingPerUser {
		return Incoming{}, "", invalid("mỗi người tạo tối đa %d webhook nhận", maxIncomingPerUser)
	}
	raw, err := json.Marshal(m)
	if err != nil {
		return Incoming{}, "", err
	}
	tok, now := NewToken(), s.d.Now()
	in := Incoming{PageID: p.ID, PageTitle: p.Title, Name: name, Target: target, Mapping: m, CreatedAt: time.Unix(now.Unix(), 0).UTC()}
	err = s.d.DB.QueryRowContext(ctx, `INSERT INTO webhooks_in(owner_id, page_id, name, token_hash, target, mapping, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`, u.ID, p.ID, name, HashToken(tok), target, string(raw), now.Unix()).Scan(&in.ID)
	return in, tok, err
}

const incomingSelect = `SELECT h.id, h.owner_id, h.page_id, p.title, h.name, h.target, h.mapping, h.paused, h.created_at
	FROM webhooks_in h JOIN pages p ON p.id = h.page_id `

func scanIncoming(row interface{ Scan(...any) error }) (Incoming, int64, error) {
	var in Incoming
	var owner, created int64
	var raw string
	if err := row.Scan(&in.ID, &owner, &in.PageID, &in.PageTitle, &in.Name, &in.Target, &raw, &in.Paused, &created); err != nil {
		return in, 0, err
	}
	in.CreatedAt = time.Unix(created, 0).UTC()
	return in, owner, json.Unmarshal([]byte(raw), &in.Mapping)
}

func (s *Service) ListIncoming(ctx context.Context, uid int64) ([]Incoming, error) {
	rows, err := s.d.DB.QueryContext(ctx, incomingSelect+`WHERE h.owner_id = ? ORDER BY h.id`, uid)
	if err != nil {
		return nil, err
	}
	out := []Incoming{}
	for rows.Next() {
		in, _, err := scanIncoming(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, in)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range out {
		if out[i].PageTitle, err = s.visibleTitle(ctx, uid, out[i].PageID, out[i].PageTitle); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// NoAccessTitle stands in for the title of a page the hook's owner can no longer view.
const NoAccessTitle = "(trang bạn không còn xem được)"

func (s *Service) visibleTitle(ctx context.Context, uid int64, pageID, title string) (string, error) {
	if pageID == "" {
		return title, nil
	}
	_, err := s.d.Pages.Access(ctx, uid, pageID)
	if errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) {
		return NoAccessTitle, nil
	}
	return title, err
}

func (s *Service) ownedIncoming(ctx context.Context, uid, id int64) (Incoming, error) {
	in, owner, err := scanIncoming(s.d.DB.QueryRowContext(ctx, incomingSelect+`WHERE h.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != uid) {
		return Incoming{}, pages.ErrNotFound
	}
	return in, err
}

// RotateIncoming replaces the hook's token; the old URL stops working at once.
func (s *Service) RotateIncoming(ctx context.Context, uid, id int64) (string, error) {
	if _, err := s.ownedIncoming(ctx, uid, id); err != nil {
		return "", err
	}
	tok := NewToken()
	_, err := s.d.DB.ExecContext(ctx, `UPDATE webhooks_in SET token_hash = ? WHERE id = ? AND owner_id = ?`, HashToken(tok), id, uid)
	return tok, err
}

func (s *Service) DeleteIncoming(ctx context.Context, uid, id int64) error {
	return s.deleteHook(ctx, "webhooks_in", "in", uid, id)
}

func (s *Service) deleteHook(ctx context.Context, table, kind string, uid, id int64) error {
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE id = ? AND owner_id = ?`, id, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return pages.ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE hook = ? AND hook_id = ?`, kind, id); err != nil {
		return err
	}
	return tx.Commit()
}

// ResumeIncoming un-pauses a hook once its creator can edit the target page again.
func (s *Service) ResumeIncoming(ctx context.Context, uid, id int64) error {
	in, err := s.ownedIncoming(ctx, uid, id)
	if err != nil {
		return err
	}
	_, why, err := s.editable(ctx, uid, in.PageID, in.Target)
	if err != nil {
		return err
	}
	if why != "" {
		return invalid("%s", why)
	}
	_, err = s.d.DB.ExecContext(ctx, `UPDATE webhooks_in SET paused = '' WHERE id = ?`, id)
	return err
}

func (s *Service) pause(ctx context.Context, id int64, why string) error {
	_, err := s.d.DB.ExecContext(ctx, `UPDATE webhooks_in SET paused = ? WHERE id = ?`, why, id)
	return err
}

func (s *Service) logDelivery(ctx context.Context, kind string, id int64, event string, status int, ok bool, tries int, detail string) error {
	if utf8.RuneCountInString(detail) > 300 {
		detail = string([]rune(detail)[:300])
	}
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO webhook_deliveries(hook, hook_id, at, event, status, ok, attempts, detail) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		kind, id, s.d.Now().Unix(), event, status, ok, tries, detail); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM webhook_deliveries WHERE hook = ? AND hook_id = ? AND id <= (
		SELECT id FROM webhook_deliveries WHERE hook = ? AND hook_id = ? ORDER BY id DESC LIMIT 1 OFFSET ?)`, kind, id, kind, id, maxLog); err != nil {
		return err
	}
	return tx.Commit()
}

// Deliveries lists a hook's log, newest first; kind is "in" or "out" and only the hook's owner may read it.
func (s *Service) Deliveries(ctx context.Context, uid int64, kind string, id int64) ([]Delivery, error) {
	var err error
	switch kind {
	case "in":
		_, err = s.ownedIncoming(ctx, uid, id)
	case "out":
		_, err = s.ownedOutgoing(ctx, uid, id)
	default:
		err = pages.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.d.DB.QueryContext(ctx, `SELECT at, event, status, ok, attempts, detail FROM webhook_deliveries
		WHERE hook = ? AND hook_id = ? ORDER BY id DESC LIMIT ?`, kind, id, maxLog)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Delivery{}
	for rows.Next() {
		var d Delivery
		var at int64
		if err := rows.Scan(&at, &d.Event, &d.Status, &d.OK, &d.Attempts, &d.Detail); err != nil {
			return nil, err
		}
		d.At = time.Unix(at, 0).UTC()
		out = append(out, d)
	}
	return out, rows.Err()
}

// IncomingURL is the secret address a hook's token is posted to.
func (s *Service) IncomingURL(tok string) string { return s.d.AppOrigin + "/hooks/in/" + tok }
