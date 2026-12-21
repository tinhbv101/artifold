// Package calfeed serves each member's secret ICS calendar of task due dates.
package calfeed

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const fetchesPerMinute = 30

var tokenRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

type Deps struct {
	DB        *sql.DB
	Pages     *pages.Service
	Snapshot  func(ctx context.Context, pageID string) (int64, []live.Record, error)
	AppOrigin string
	Now       func() time.Time
}

type Service struct {
	d     Deps
	host  string
	perIP *ratelimit.Limiter
}

func New(d Deps) *Service {
	host := "artifold"
	if u, err := url.Parse(d.AppOrigin); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	return &Service{d: d, host: host, perIP: ratelimit.New(fetchesPerMinute, time.Minute, d.Now)}
}

// Feed is a member's calendar setting; the token itself is never stored or shown again.
type Feed struct {
	On           bool      `json:"on"`
	PinnedBoards bool      `json:"pinned_boards"`
	CreatedAt    time.Time `json:"created_at,omitzero"`
}

func hash(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

func (s *Service) Feed(ctx context.Context, uid int64) (Feed, error) {
	var f Feed
	var created int64
	err := s.d.DB.QueryRowContext(ctx, `SELECT pinned_boards, created_at FROM calendar_feeds WHERE user_id = ?`, uid).Scan(&f.PinnedBoards, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return Feed{}, nil
	}
	f.On, f.CreatedAt = err == nil, time.Unix(created, 0).UTC()
	return f, err
}

// Rotate turns the feed on, or gives it a new token; the old URL stops working at once.
func (s *Service) Rotate(ctx context.Context, uid int64) (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	tok := hex.EncodeToString(b)
	_, err := s.d.DB.ExecContext(ctx, `INSERT INTO calendar_feeds(user_id, token_hash, created_at) VALUES (?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET token_hash = excluded.token_hash, created_at = excluded.created_at`, uid, hash(tok), s.d.Now().Unix())
	return tok, err
}

// SetPinned chooses whether every dated card of the member's pinned task boards is listed too.
func (s *Service) SetPinned(ctx context.Context, uid int64, on bool) error {
	res, err := s.d.DB.ExecContext(ctx, `UPDATE calendar_feeds SET pinned_boards = ? WHERE user_id = ?`, on, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return pages.ErrNotFound
	}
	return nil
}

func (s *Service) Revoke(ctx context.Context, uid int64) error {
	_, err := s.d.DB.ExecContext(ctx, `DELETE FROM calendar_feeds WHERE user_id = ?`, uid)
	return err
}

func (s *Service) URL(tok string) string { return s.d.AppOrigin + "/cal/" + tok + ".ics" }

// ServeICS answers GET /cal/{file}; access to every board is checked again on each request.
func (s *Service) ServeICS(w http.ResponseWriter, r *http.Request) {
	if !s.perIP.Allow(ratelimit.ClientIP(r)) {
		http.Error(w, "too many requests", http.StatusTooManyRequests)
		return
	}
	tok, ok := strings.CutSuffix(r.PathValue("file"), ".ics")
	if !ok || !tokenRe.MatchString(tok) {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	var uid int64
	var pinned bool
	err := s.d.DB.QueryRowContext(ctx, `SELECT user_id, pinned_boards FROM calendar_feeds WHERE token_hash = ?`, hash(tok)).Scan(&uid, &pinned)
	if errors.Is(err, sql.ErrNoRows) {
		http.NotFound(w, r)
		return
	}
	var name string
	var items []Item
	if err == nil {
		name, items, err = s.items(ctx, uid, pinned)
	}
	if errors.Is(err, pages.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		log.Printf("calendar feed %d: %v", uid, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write(Render("Việc của "+name, s.d.Now(), items))
}

func (s *Service) items(ctx context.Context, uid int64, pinned bool) (string, []Item, error) {
	ids, err := s.d.Pages.LivePageIDs(ctx, tasks.Kind.Name)
	if err != nil {
		return "", nil, err
	}
	var out []Item
	for _, id := range ids {
		p, err := s.d.Pages.Access(ctx, uid, id)
		if errors.Is(err, pages.ErrNotFound) {
			continue
		}
		if err != nil {
			return "", nil, err
		}
		_, recs, err := s.d.Snapshot(ctx, id)
		if err != nil {
			return "", nil, err
		}
		out = append(out, s.boardItems(p, recs, uid, pinned && p.Pinned)...)
	}
	slices.SortFunc(out, func(a, b Item) int { return cmp.Or(strings.Compare(a.Date, b.Date), strings.Compare(a.UID, b.UID)) })
	name, err := s.userName(ctx, uid)
	return name, out, err
}

func (s *Service) userName(ctx context.Context, uid int64) (string, error) {
	var name, email string
	err := s.d.DB.QueryRowContext(ctx, `SELECT name, email FROM users WHERE id = ?`, uid).Scan(&name, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return "", pages.ErrNotFound
	}
	return cmp.Or(name, email), err
}

func (s *Service) boardItems(p pages.Page, recs []live.Record, uid int64, all bool) []Item {
	b := tasks.Load(recs)
	var out []Item
	for _, col := range b.Columns() {
		for _, c := range b.Cards(col.ID) {
			if c.Due == "" || !(all || slices.Contains(c.Assignees, uid)) {
				continue
			}
			summary := c.Title
			if col.IsDone() {
				summary = "✓ " + summary
			}
			out = append(out, Item{UID: p.ID + "-" + c.ID + "@" + s.host, Date: c.Due, Summary: summary,
				Description: "Bảng: " + p.Title + "\nCột: " + col.Title, URL: s.d.AppOrigin + "/a/" + p.ID})
		}
	}
	return out
}
