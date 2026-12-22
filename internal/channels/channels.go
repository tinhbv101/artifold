// Package channels posts team page activity to Slack and Telegram channels that admins configure.
package channels

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"teampages/internal/i18n"
	"time"
	"unicode/utf8"

	"teampages/internal/notify"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

const (
	KindSlack    = "slack"
	KindTelegram = "telegram"

	slackHost    = "https://hooks.slack.com"
	telegramHost = "https://api.telegram.org"
	maxNameRunes = 60
	sealUser     = 0
)

var (
	slackRe    = regexp.MustCompile(`^https://hooks\.slack\.com(/services/[A-Za-z0-9_-]+(?:/[A-Za-z0-9_-]+)*)$`)
	tokenRe    = regexp.MustCompile(`^[0-9]{3,20}:[A-Za-z0-9_-]{20,100}$`)
	chatRe     = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z0-9_]{5,32})$`)
	errBadName = fmt.Errorf("%w: tên kênh từ 1 đến %d ký tự", pages.ErrInvalid, maxNameRunes)
)

// Input is a new channel; WorkspaceID 0 makes it a team channel.
type Input struct {
	Kind, Name, WebhookURL, BotToken, ChatID string
	WorkspaceID                              int64
	Lang                                     string
}

type Channel struct {
	ID               int64
	Kind, Name, Hint string
	Lang             string
	WorkspaceID      int64
	CreatedAt        time.Time
}

type secret struct {
	Path  string `json:"path,omitempty"`
	Token string `json:"token,omitempty"`
	Chat  string `json:"chat,omitempty"`
}

type target struct {
	Channel
	secret
}

type Service struct {
	db        *sql.DB
	sealer    *notion.Sealer
	pages     notify.Viewer
	users     notify.Namer
	appOrigin string
	now       func() time.Time

	client                  *http.Client
	slackBase, telegramBase string
	retryDelay, every       time.Duration
	onResult                func(error)

	mu      sync.Mutex
	pending []event
	dropped int
}

func New(d *sql.DB, sealer *notion.Sealer, pv notify.Viewer, users notify.Namer, appOrigin string, now func() time.Time) *Service {
	return &Service{db: d, sealer: sealer, pages: pv, users: users, appOrigin: strings.TrimRight(appOrigin, "/"), now: now,
		client:    &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		slackBase: slackHost, telegramBase: telegramHost, retryDelay: 2 * time.Second, every: time.Minute}
}

// OnResult gets every channel post's outcome, nil on success; call it before Run.
func (s *Service) OnResult(fn func(error)) { s.onResult = fn }

func validate(in Input) (secret, string, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" || utf8.RuneCountInString(name) > maxNameRunes {
		return secret{}, "", errBadName
	}
	switch in.Kind {
	case KindSlack:
		m := slackRe.FindStringSubmatch(strings.TrimSpace(in.WebhookURL))
		if m == nil {
			return secret{}, "", fmt.Errorf("%w: địa chỉ webhook phải có dạng https://hooks.slack.com/services/…", pages.ErrInvalid)
		}
		return secret{Path: m[1]}, "Slack webhook " + mask(m[1]), nil
	case KindTelegram:
		tok, chat := strings.TrimSpace(in.BotToken), strings.TrimSpace(in.ChatID)
		if !tokenRe.MatchString(tok) {
			return secret{}, "", fmt.Errorf("%w: bot token Telegram không hợp lệ", pages.ErrInvalid)
		}
		if !chatRe.MatchString(chat) {
			return secret{}, "", fmt.Errorf("%w: chat id phải là số hoặc @tên_kênh", pages.ErrInvalid)
		}
		return secret{Token: tok, Chat: chat}, "Telegram bot " + mask(tok) + ", chat " + mask(chat), nil
	}
	return secret{}, "", fmt.Errorf("%w: chọn Slack hoặc Telegram", pages.ErrInvalid)
}

func mask(s string) string {
	if len(s) <= 8 {
		return "…"
	}
	return "…" + s[len(s)-4:]
}

// Add validates and stores a channel; its secret is sealed and never shown again.
func (s *Service) Add(ctx context.Context, in Input) error {
	sec, hint, err := validate(in)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(sec)
	if err != nil {
		return err
	}
	sealed, err := s.sealer.Seal(sealUser, plain)
	if err != nil {
		return err
	}
	var ws sql.NullInt64
	if in.WorkspaceID != 0 {
		var n int
		if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM workspaces WHERE id = ?`, in.WorkspaceID).Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("%w: không gian làm việc không tồn tại", pages.ErrInvalid)
		}
		ws = sql.NullInt64{Int64: in.WorkspaceID, Valid: true}
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO team_channels(kind, name, secret, hint, created_at, workspace_id, lang) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		in.Kind, strings.TrimSpace(in.Name), sealed, hint, s.now().Unix(), ws, i18n.Normalize(in.Lang))
	return err
}

func (s *Service) Delete(ctx context.Context, id int64) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM team_channels WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return errors.Join(err, pages.ErrNotFound)
	}
	return nil
}

func (s *Service) List(ctx context.Context) ([]Channel, error) {
	targets, err := s.load(ctx, 0, false)
	out := make([]Channel, 0, len(targets))
	for _, t := range targets {
		out = append(out, t.Channel)
	}
	return out, err
}

func (s *Service) load(ctx context.Context, id int64, open bool) ([]target, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, name, hint, secret, created_at, COALESCE(workspace_id, 0), lang FROM team_channels
		WHERE ?1 = 0 OR id = ?1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []target
	for rows.Next() {
		var t target
		var sealed []byte
		var created int64
		if err := rows.Scan(&t.ID, &t.Kind, &t.Name, &t.Hint, &sealed, &created, &t.WorkspaceID, &t.Lang); err != nil {
			return nil, err
		}
		t.CreatedAt = time.Unix(created, 0).UTC()
		if open {
			if t.secret, err = s.open(sealed); err != nil {
				log.Printf("channels: %d %s: %v", t.ID, t.Name, err)
				continue
			}
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Service) open(sealed []byte) (secret, error) {
	plain, err := s.sealer.Open(sealUser, sealed)
	if err != nil {
		return secret{}, err
	}
	var sec secret
	return sec, json.Unmarshal(plain, &sec)
}
