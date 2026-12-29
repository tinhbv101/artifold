// Package livedata stores users' Notion connections and pages' data sources, and serves the data to pages.
package livedata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

const (
	maxSources   = 20
	maxRows      = 2000
	cacheTTL     = 60 * time.Second
	errTTL       = 10 * time.Second
	fetchTimeout = 20 * time.Second
)

var (
	ErrNotConnected = errors.New("connect Notion in Settings first")

	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)
	dsIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

type Connection struct {
	Workspace             string
	Connected, Unreadable bool
}

type Source struct {
	Name, DataSourceID, Title string
	Properties                []string
}

type SourceInput struct {
	Name, Notion string
	Properties   []string
}

type Service struct {
	db      *sql.DB
	pages   *pages.Service
	nc      *notion.Client
	sealer  *notion.Sealer
	now     func() time.Time
	timeout time.Duration // per Notion request; tests shorten it
	cache   *cache
}

func NewService(db *sql.DB, ps *pages.Service, nc *notion.Client, sealer *notion.Sealer, now func() time.Time) *Service {
	return &Service{db: db, pages: ps, nc: nc, sealer: sealer, now: now, timeout: fetchTimeout, cache: newCache()}
}

func (s *Service) Connection(ctx context.Context, u auth.User) (Connection, error) {
	var enc []byte
	var ws string
	err := s.db.QueryRowContext(ctx, `SELECT token_enc, workspace_name FROM notion_connections WHERE user_id = ?`, u.ID).Scan(&enc, &ws)
	if errors.Is(err, sql.ErrNoRows) {
		return Connection{}, nil
	}
	if err != nil {
		return Connection{}, err
	}
	_, err = s.sealer.Open(u.ID, enc)
	return Connection{Workspace: ws, Connected: true, Unreadable: err != nil}, nil
}

// token returns the user's Notion token, ErrNotConnected or notion.ErrUnreadable.
func (s *Service) token(ctx context.Context, userID int64) (string, error) {
	var enc []byte
	err := s.db.QueryRowContext(ctx, `SELECT token_enc FROM notion_connections WHERE user_id = ?`, userID).Scan(&enc)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotConnected
	}
	if err != nil {
		return "", err
	}
	plain, err := s.sealer.Open(userID, enc)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

// Connect checks the token with Notion, stores it, and returns the user's sources it cannot read.
func (s *Service) Connect(ctx context.Context, u auth.User, token string) ([]Source, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, fmt.Errorf("%w: paste a Notion integration token", pages.ErrInvalid)
	}
	mctx, cancel := context.WithTimeout(ctx, s.timeout)
	ws, err := s.nc.Me(mctx, token)
	cancel()
	var apiErr *notion.APIError
	if errors.As(err, &apiErr) && (apiErr.Status == 401 || apiErr.Status == 403) {
		return nil, fmt.Errorf("%w: Notion did not accept this token", pages.ErrInvalid)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: could not reach Notion, try again", pages.ErrInvalid)
	}
	enc, err := s.sealer.Seal(u.ID, []byte(token))
	if err != nil {
		return nil, err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO notion_connections(user_id, token_enc, workspace_name, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET token_enc = excluded.token_enc, workspace_name = excluded.workspace_name,
		created_at = excluded.created_at`, u.ID, enc, ws, s.now().Unix())
	if err != nil {
		return nil, err
	}
	s.cache.clear()
	srcs, err := s.listSources(ctx, `JOIN pages p ON p.id = d.page_id WHERE p.owner_id = ? AND p.deleted_at IS NULL`, u.ID)
	if err != nil {
		return nil, err
	}
	var unreadable []Source
	for _, src := range srcs {
		if s.check(ctx, token, src.DataSourceID, src.Properties) != nil {
			unreadable = append(unreadable, src)
		}
	}
	return unreadable, nil
}

func (s *Service) Disconnect(ctx context.Context, u auth.User) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM notion_connections WHERE user_id = ?`, u.ID)
	s.cache.clear()
	return err
}

// check runs a one-row query to prove the token can read the data source.
func (s *Service) check(ctx context.Context, token, dsID string, props []string) error {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	_, _, err := s.nc.Query(ctx, token, dsID, props, 1)
	return err
}

// Sources lists a page's sources for anyone who may view it.
func (s *Service) Sources(ctx context.Context, u auth.User, pageID string) ([]Source, error) {
	p, err := s.pages.Get(ctx, u, pageID)
	if err != nil {
		return nil, err
	}
	if p.DeletedAt != nil {
		return nil, pages.ErrNotFound
	}
	return s.listSources(ctx, `WHERE d.page_id = ?`, pageID)
}

// HasSources reports whether a page shows live data.
func (s *Service) HasSources(ctx context.Context, pageID string) (has bool, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page_data_sources WHERE page_id = ?)`, pageID).Scan(&has)
	return has, err
}

func (s *Service) listSources(ctx context.Context, where string, args ...any) ([]Source, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT d.name, d.data_source_id, d.title, d.properties
		FROM page_data_sources d `+where+` ORDER BY d.page_id, d.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var src Source
		var props string
		if err := rows.Scan(&src.Name, &src.DataSourceID, &src.Title, &props); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(props), &src.Properties); err != nil {
			return nil, err
		}
		out = append(out, src)
	}
	return out, rows.Err()
}
