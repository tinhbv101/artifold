package webhooks

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/pages"
)

// Outgoing is an event subscription on one page or one workspace; its secret is only returned by CreateOutgoing.
type Outgoing struct {
	ID            int64     `json:"id"`
	PageID        string    `json:"page_id,omitempty"`
	PageTitle     string    `json:"page_title,omitempty"`
	WorkspaceID   int64     `json:"workspace_id,omitempty"`
	WorkspaceName string    `json:"workspace_name,omitempty"`
	URL           string    `json:"url"`
	Events        []string  `json:"events"`
	CreatedAt     time.Time `json:"created_at"`
}

func (s *Service) checkURL(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return invalid("địa chỉ không hợp lệ")
	}
	base := *u
	base.RawQuery, base.ForceQuery = "", false
	if err := s.d.Guard.CheckURL(ctx, base.String()); err != nil {
		return fmt.Errorf("%w: %v", pages.ErrInvalid, err)
	}
	return nil
}

func cleanEvents(in []string) ([]string, error) {
	var out []string
	for _, ev := range in {
		ev = strings.TrimSpace(ev)
		if !slices.Contains(events.Types, ev) {
			return nil, invalid("không có sự kiện %q", ev)
		}
		if !slices.Contains(out, ev) {
			out = append(out, ev)
		}
	}
	if len(out) == 0 {
		return nil, invalid("chọn ít nhất một sự kiện")
	}
	slices.SortFunc(out, func(a, b string) int { return slices.Index(events.Types, a) - slices.Index(events.Types, b) })
	return out, nil
}

func (s *Service) inWorkspace(ctx context.Context, u auth.User, wsID int64) (string, bool, error) {
	list, err := s.d.Pages.Workspaces(ctx, u)
	if err != nil {
		return "", false, err
	}
	for _, w := range list {
		if w.ID == wsID {
			return w.Name, true, nil
		}
	}
	return "", false, nil
}

// CreateOutgoing subscribes rawURL to evs on pageID (which u can view) or on workspace wsID (of which u is a member)
// and returns the signing secret once.
func (s *Service) CreateOutgoing(ctx context.Context, u auth.User, pageID string, wsID int64, rawURL string, evs []string) (Outgoing, string, error) {
	evs, err := cleanEvents(evs)
	if err != nil {
		return Outgoing{}, "", err
	}
	rawURL = strings.TrimSpace(rawURL)
	if len(rawURL) > 500 {
		return Outgoing{}, "", invalid("địa chỉ dài tối đa 500 ký tự")
	}
	if err := s.checkURL(ctx, rawURL); err != nil {
		return Outgoing{}, "", err
	}
	out := Outgoing{URL: rawURL, Events: evs, CreatedAt: time.Unix(s.d.Now().Unix(), 0).UTC()}
	switch {
	case (pageID == "") == (wsID == 0):
		return Outgoing{}, "", invalid("chọn một trang hoặc một không gian")
	case pageID != "":
		p, err := s.d.Pages.Access(ctx, u.ID, pageID)
		if err != nil {
			return Outgoing{}, "", err
		}
		out.PageID, out.PageTitle = p.ID, p.Title
	default:
		name, ok, err := s.inWorkspace(ctx, u, wsID)
		if err != nil {
			return Outgoing{}, "", err
		}
		if !ok {
			return Outgoing{}, "", pages.ErrNotFound
		}
		out.WorkspaceID, out.WorkspaceName = wsID, name
	}
	var n int
	if err := s.d.DB.QueryRowContext(ctx, `SELECT count(*) FROM webhooks_out WHERE owner_id = ?`, u.ID).Scan(&n); err != nil {
		return Outgoing{}, "", err
	}
	if n >= maxOutgoingPerUser {
		return Outgoing{}, "", invalid("mỗi người tạo tối đa %d webhook gửi", maxOutgoingPerUser)
	}
	secret := "whsec_" + NewToken()
	sealed, err := s.d.Sealer.Seal(u.ID, []byte(secret))
	if err != nil {
		return Outgoing{}, "", err
	}
	err = s.d.DB.QueryRowContext(ctx, `INSERT INTO webhooks_out(owner_id, page_id, workspace_id, url, events, secret, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`, u.ID, sql.NullString{String: pageID, Valid: pageID != ""}, sql.NullInt64{Int64: wsID, Valid: wsID != 0},
		rawURL, ","+strings.Join(evs, ",")+",", sealed, out.CreatedAt.Unix()).Scan(&out.ID)
	return out, secret, err
}

const outgoingSelect = `SELECT o.id, o.owner_id, COALESCE(o.page_id, ''), COALESCE(p.title, ''), COALESCE(o.workspace_id, 0), COALESCE(w.name, ''),
	o.url, o.events, o.created_at FROM webhooks_out o LEFT JOIN pages p ON p.id = o.page_id LEFT JOIN workspaces w ON w.id = o.workspace_id `

func scanOutgoing(row interface{ Scan(...any) error }) (Outgoing, int64, error) {
	var o Outgoing
	var owner, created int64
	var evs string
	if err := row.Scan(&o.ID, &owner, &o.PageID, &o.PageTitle, &o.WorkspaceID, &o.WorkspaceName, &o.URL, &evs, &created); err != nil {
		return o, 0, err
	}
	o.Events = strings.Split(strings.Trim(evs, ","), ",")
	o.CreatedAt = time.Unix(created, 0).UTC()
	return o, owner, nil
}

func (s *Service) ListOutgoing(ctx context.Context, uid int64) ([]Outgoing, error) {
	rows, err := s.d.DB.QueryContext(ctx, outgoingSelect+`WHERE o.owner_id = ? ORDER BY o.id`, uid)
	if err != nil {
		return nil, err
	}
	out := []Outgoing{}
	for rows.Next() {
		o, _, err := scanOutgoing(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, o)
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

func (s *Service) ownedOutgoing(ctx context.Context, uid, id int64) (Outgoing, error) {
	o, owner, err := scanOutgoing(s.d.DB.QueryRowContext(ctx, outgoingSelect+`WHERE o.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && owner != uid) {
		return Outgoing{}, pages.ErrNotFound
	}
	return o, err
}

func (s *Service) DeleteOutgoing(ctx context.Context, uid, id int64) error {
	return s.deleteHook(ctx, "webhooks_out", "out", uid, id)
}

// Publish queues ev for delivery without blocking; events past the queue cap are dropped and logged.
func (s *Service) Publish(ev events.Event) {
	select {
	case s.queue <- ev:
	default:
		s.dropped()
	}
}

// Run turns queued events into deliveries with a fixed pool of workers until ctx ends, then waits for sends in flight.
func (s *Service) Run(ctx context.Context) {
	s.sched.start(ctx)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case ev := <-s.queue:
					s.handle(ctx, ev)
				}
			}
		}()
	}
	wg.Wait()
	s.sched.senders.Wait()
}

type subscriber struct {
	id, owner, ws int64
	url           string
	sealed        []byte
}

func (s *Service) subscribers(ctx context.Context, ev events.Event) ([]subscriber, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT o.id, o.owner_id, COALESCE(o.workspace_id, 0), o.url, o.secret FROM webhooks_out o
		WHERE instr(o.events, ?) > 0 AND (o.page_id = ? OR o.workspace_id = (SELECT workspace_id FROM pages WHERE id = ?)) ORDER BY o.id`,
		","+ev.Type+",", ev.PageID, ev.PageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []subscriber
	for rows.Next() {
		var sub subscriber
		if err := rows.Scan(&sub.id, &sub.owner, &sub.ws, &sub.url, &sub.sealed); err != nil {
			return nil, err
		}
		out = append(out, sub)
	}
	return out, rows.Err()
}

func (s *Service) handle(ctx context.Context, ev events.Event) {
	subs, err := s.subscribers(ctx, ev)
	if err != nil {
		log.Printf("webhooks %s: %v", ev.Type, err)
		return
	}
	for _, sub := range subs {
		if err := s.queueDelivery(ctx, sub, ev); err != nil && ctx.Err() == nil {
			log.Printf("webhook out %d: %v", sub.id, err)
		}
	}
}

type pageRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	URL   string `json:"url"`
	Kind  string `json:"kind,omitempty"`
}

type actorRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type payload struct {
	ID        string         `json:"id"`
	Type      string         `json:"type"`
	CreatedAt string         `json:"created_at"`
	Page      pageRef        `json:"page"`
	Actor     *actorRef      `json:"actor,omitempty"`
	Data      map[string]any `json:"data,omitempty"`
}

// queueDelivery queues ev for one subscriber when its owner can still view the page (and is still in the workspace).
func (s *Service) queueDelivery(ctx context.Context, sub subscriber, ev events.Event) error {
	p, err := s.d.Pages.Access(ctx, sub.owner, ev.PageID)
	if errors.Is(err, pages.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if sub.ws != 0 {
		u, err := s.d.Users.UserByID(ctx, sub.owner)
		if err != nil {
			return err
		}
		if _, ok, err := s.inWorkspace(ctx, u, sub.ws); err != nil || !ok {
			return err
		}
	}
	secret, err := s.d.Sealer.Open(sub.owner, sub.sealed)
	if err != nil {
		return err
	}
	body := payload{ID: NewToken()[:32], Type: ev.Type, CreatedAt: ev.At.UTC().Format(time.RFC3339), Data: ev.Data,
		Page: pageRef{ID: p.ID, Title: p.Title, URL: s.d.AppOrigin + "/a/" + p.ID, Kind: p.LiveKind}}
	if ev.ActorID > 0 {
		if a, err := s.d.Users.UserByID(ctx, ev.ActorID); err == nil {
			body.Actor = &actorRef{ID: a.ID, Name: a.Name}
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if !s.sched.add(s, &job{sub: sub, event: ev.Type, secret: secret, body: raw}) {
		return errors.New("quá nhiều lần gửi đang chờ cho chủ webhook này")
	}
	return nil
}

func (s *Service) send(ctx context.Context, rawURL string, secret []byte, evType string, body []byte) (int, error) {
	if err := s.checkURL(ctx, rawURL); err != nil {
		return 0, errors.New("địa chỉ không được phép")
	}
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	ts := s.d.Now().Unix()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Artifold-Webhooks/1")
	req.Header.Set(EventHeader, evType)
	req.Header.Set(TimestampHeader, strconv.FormatInt(ts, 10))
	req.Header.Set(SignatureHeader, Sign(secret, ts, body))
	resp, err := s.d.Client.Do(req)
	if err != nil {
		return 0, errors.New("không kết nối được máy nhận")
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode, nil
}
