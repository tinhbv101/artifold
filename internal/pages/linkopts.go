package pages

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
)

const (
	defaultLinkPasswordIter  = 600_000
	minLinkPasswordRunes     = 8
	maxLinkPasswordRunes     = 128
	MaxGuestNameRunes        = 50
	MaxGuestCommentRunes     = 1000
	MaxGuestCommentsPerPage  = 200
	GuestCommentsPerLinkHour = 30
)

var linkPasswordIter = defaultLinkPasswordIter

var ErrLinkExpired = errors.New("public link expired")

var ErrGuestLimit = errors.New("trang đã nhận đủ bình luận của khách")

type LinkOptions struct {
	Token         string
	ExpiresAt     time.Time
	HasPassword   bool
	GuestComments bool
}

type LinkUpdate struct {
	ExpiresAt     time.Time
	Password      string
	ClearPassword bool
	GuestComments bool
}

func (s *Service) PublicLinkOptions(ctx context.Context, u auth.User, id string) (LinkOptions, error) {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return LinkOptions{}, err
	}
	var o LinkOptions
	var exp sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT token, expires_at, password_hash IS NOT NULL, guest_comments FROM page_links WHERE page_id = ?`, id).
		Scan(&o.Token, &exp, &o.HasPassword, &o.GuestComments)
	if errors.Is(err, sql.ErrNoRows) {
		return LinkOptions{}, nil
	}
	if exp.Valid {
		o.ExpiresAt = time.Unix(exp.Int64, 0)
	}
	return o, err
}

func (s *Service) SetPublicLinkOptions(ctx context.Context, u auth.User, id string, up LinkUpdate) error {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return err
	}
	var exp sql.NullInt64
	if !up.ExpiresAt.IsZero() {
		if !up.ExpiresAt.After(s.now()) {
			return fmt.Errorf("%w: ngày hết hạn phải ở tương lai", ErrInvalid)
		}
		exp = sql.NullInt64{Int64: up.ExpiresAt.Unix(), Valid: true}
	}
	var oldExp sql.NullInt64
	var gen int64
	err := s.db.QueryRowContext(ctx, `SELECT expires_at, gen FROM page_links WHERE page_id = ?`, id).Scan(&oldExp, &gen)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: hãy bật liên kết công khai trước", ErrInvalid)
	}
	if err != nil {
		return err
	}
	password := "kept"
	if up.Password != "" {
		password = "set"
	} else if up.ClearPassword {
		password = "cleared"
	}
	if password != "kept" || oldExp != exp {
		if gen, err = newLinkGen(); err != nil {
			return err
		}
	}
	const owned = `page_id IN (SELECT id FROM pages WHERE owner_id = ?)`
	q := `UPDATE page_links SET expires_at = ?, guest_comments = ?, gen = ? WHERE page_id = ? AND ` + owned
	args := []any{exp, up.GuestComments, gen, id}
	switch password {
	case "set":
		if n := utf8.RuneCountInString(up.Password); n < minLinkPasswordRunes || n > maxLinkPasswordRunes {
			return fmt.Errorf("%w: mật khẩu dài %d–%d ký tự", ErrInvalid, minLinkPasswordRunes, maxLinkPasswordRunes)
		}
		salt := make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return err
		}
		hash, err := pbkdf2.Key(sha256.New, up.Password, salt, linkPasswordIter, 32)
		if err != nil {
			return err
		}
		q = `UPDATE page_links SET expires_at = ?, guest_comments = ?, gen = ?, password_hash = ?, password_salt = ?, password_iter = ? WHERE page_id = ? AND ` + owned
		args = []any{exp, up.GuestComments, gen, hash, salt, linkPasswordIter, id}
	case "cleared":
		q = `UPDATE page_links SET expires_at = ?, guest_comments = ?, gen = ?, password_hash = NULL, password_salt = NULL, password_iter = 0 WHERE page_id = ? AND ` + owned
	}
	res, err := s.db.ExecContext(ctx, q, append(args, u.ID)...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, fmt.Errorf("%w: hãy bật liên kết công khai trước", ErrInvalid))
	}
	s.accessChanged(id)
	details := map[string]any{"password": password, "guest_comments": up.GuestComments}
	if exp.Valid {
		details["expires_at"] = time.Unix(exp.Int64, 0).UTC().Format(time.RFC3339)
	}
	s.audit(ctx, u.ID, "public_link_options", id, details)
	return nil
}

func (s *Service) CheckLinkPassword(ctx context.Context, token, password string) (bool, error) {
	var hash, salt []byte
	var iter int
	err := s.db.QueryRowContext(ctx, `SELECT password_hash, password_salt, password_iter FROM page_links WHERE token = ?`, token).Scan(&hash, &salt, &iter)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && hash == nil) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	got, err := pbkdf2.Key(sha256.New, password, salt, iter, len(hash))
	if err != nil {
		return false, err
	}
	return hmac.Equal(got, hash), nil
}

func (s *Service) OnGuestComment(fn func(pageID string, c Comment)) { s.onGuestComment = fn }

func GuestText(name, body string) (string, string, error) {
	name, body = strings.TrimSpace(name), strings.TrimSpace(body)
	if n := utf8.RuneCountInString(name); n == 0 || n > MaxGuestNameRunes {
		return "", "", fmt.Errorf("%w: tên dài 1–%d ký tự", ErrInvalid, MaxGuestNameRunes)
	}
	if n := utf8.RuneCountInString(body); n == 0 || n > MaxGuestCommentRunes {
		return "", "", fmt.Errorf("%w: bình luận dài 1–%d ký tự", ErrInvalid, MaxGuestCommentRunes)
	}
	return name, body, nil
}

func (s *Service) guestPage(ctx context.Context, token string) (PublicPage, error) {
	p, err := s.PublicPage(ctx, token)
	if err != nil {
		return p, err
	}
	if !p.GuestComments {
		return p, ErrForbidden
	}
	return p, nil
}

func (s *Service) AddGuestComment(ctx context.Context, token, name, body string) (Comment, error) {
	p, err := s.guestPage(ctx, token)
	if err != nil {
		return Comment{}, err
	}
	if p.LiveKind != "" {
		return Comment{}, ErrForbidden
	}
	name, body, err = GuestText(name, body)
	if err != nil {
		return Comment{}, err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM page_guest_comments WHERE page_id = ?`, p.ID).Scan(&n); err != nil {
		return Comment{}, err
	}
	if n >= MaxGuestCommentsPerPage {
		return Comment{}, ErrGuestLimit
	}
	c := Comment{AuthorName: name, Body: body, CreatedAt: time.Unix(s.now().Unix(), 0).UTC(), Guest: true}
	err = s.db.QueryRowContext(ctx, `INSERT INTO page_guest_comments(page_id, name, body, created_at) VALUES (?, ?, ?, ?) RETURNING id`,
		p.ID, name, body, c.CreatedAt.Unix()).Scan(&c.ID)
	if err != nil {
		return Comment{}, err
	}
	if s.onGuestComment != nil {
		s.onGuestComment(p.ID, c)
	}
	return c, nil
}

func (s *Service) ListGuestComments(ctx context.Context, token string) ([]Comment, error) {
	p, err := s.guestPage(ctx, token)
	if err != nil {
		return nil, err
	}
	return s.guestComments(ctx, p.ID, false)
}

func (s *Service) guestComments(ctx context.Context, pageID string, withHidden bool) ([]Comment, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, body, created_at, hidden FROM page_guest_comments
		WHERE page_id = ? AND (? OR hidden = 0) ORDER BY id`, pageID, withHidden)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Comment
	for rows.Next() {
		c := Comment{Guest: true}
		var created int64
		if err := rows.Scan(&c.ID, &c.AuthorName, &c.Body, &created, &c.Hidden); err != nil {
			return nil, err
		}
		c.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Service) HideGuestComment(ctx context.Context, u auth.User, id string, commentID int64, hidden bool) error {
	return s.moderateGuest(ctx, u, id, `UPDATE page_guest_comments SET hidden = ? WHERE id = ? AND page_id = ?`, hidden, commentID, id)
}

func (s *Service) DeleteGuestComment(ctx context.Context, u auth.User, id string, commentID int64) error {
	return s.moderateGuest(ctx, u, id, `DELETE FROM page_guest_comments WHERE id = ? AND page_id = ?`, commentID, id)
}

func (s *Service) moderateGuest(ctx context.Context, u auth.User, id, q string, args ...any) error {
	if _, err := s.authorize(ctx, u, id, RoleEdit); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, q, args...)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, ErrNotFound)
	}
	return nil
}

func (s *Service) PublicGuestLive(ctx context.Context, pageID string, gen int64) (PublicPage, error) {
	var tok string
	err := s.db.QueryRowContext(ctx, `SELECT token FROM page_links WHERE page_id = ? AND gen = ?`, pageID, gen).Scan(&tok)
	if errors.Is(err, sql.ErrNoRows) {
		return PublicPage{}, ErrNotFound
	}
	if err != nil {
		return PublicPage{}, err
	}
	return s.guestPage(ctx, tok)
}

// LinkZone is the time zone of link expiry days: a link set to expire on a day stops at the end of that day here.
var LinkZone = time.FixedZone("ICT", 7*3600)

// LinkPatch changes only the options it names. Expires is a YYYY-MM-DD day in LinkZone, or "" for no expiry.
type LinkPatch struct {
	Expires       *string
	Password      string
	ClearPassword bool
	GuestComments *bool
}

// LinkExpiryDay turns a YYYY-MM-DD day into the instant the link stops working.
func LinkExpiryDay(day string) (time.Time, error) {
	d, err := time.ParseInLocation("2006-01-02", day, LinkZone)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: ngày hết hạn không hợp lệ", ErrInvalid)
	}
	return d.AddDate(0, 0, 1), nil
}

// LinkReopens tells whether setting the last day to expires ("" for none, nil to keep) makes an expired link work again.
func (s *Service) LinkReopens(ctx context.Context, u auth.User, id string, expires *string) (bool, error) {
	cur, err := s.PublicLinkOptions(ctx, u, id)
	if err != nil || expires == nil || cur.Token == "" || cur.ExpiresAt.IsZero() || cur.ExpiresAt.After(s.now()) {
		return false, err
	}
	if *expires == "" {
		return true, nil
	}
	until, err := LinkExpiryDay(*expires)
	return err == nil && until.After(s.now()), err
}

func (s *Service) PatchPublicLinkOptions(ctx context.Context, u auth.User, id string, p LinkPatch) (LinkOptions, error) {
	cur, err := s.PublicLinkOptions(ctx, u, id)
	if err != nil {
		return LinkOptions{}, err
	}
	up := LinkUpdate{ExpiresAt: cur.ExpiresAt, Password: p.Password, ClearPassword: p.ClearPassword, GuestComments: cur.GuestComments}
	if p.Expires != nil {
		up.ExpiresAt = time.Time{}
		if *p.Expires != "" {
			if up.ExpiresAt, err = LinkExpiryDay(*p.Expires); err != nil {
				return LinkOptions{}, err
			}
		}
	}
	if p.GuestComments != nil {
		up.GuestComments = *p.GuestComments
	}
	if err := s.SetPublicLinkOptions(ctx, u, id, up); err != nil {
		return LinkOptions{}, err
	}
	return s.PublicLinkOptions(ctx, u, id)
}
