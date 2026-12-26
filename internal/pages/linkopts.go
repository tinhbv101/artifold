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
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
)

const (
	defaultLinkPasswordIter  = 600_000
	linkYears                = 10
	minLinkPasswordRunes     = 8
	maxLinkPasswordRunes     = 128
	MaxGuestNameRunes        = 50
	MaxGuestCommentRunes     = 1000
	MaxGuestCommentsPerPage  = 200
	GuestCommentsPerLinkHour = 30
)

var linkPasswordIter = defaultLinkPasswordIter

var errLinkOff = fmt.Errorf("%w: hãy bật liên kết công khai trước", ErrInvalid)

var ErrLinkExpired = errors.New("public link expired")

// LinkPendingError answers a public link before its opening time; it tells nothing of the page.
type LinkPendingError struct{ OpensAt time.Time }

func (e *LinkPendingError) Error() string { return "public link not open yet" }

var ErrGuestLimit = errors.New("trang đã nhận đủ bình luận của khách")

// LinkOptions are the settings of a public link. OpensAt is zero once the opening time has passed.
type LinkOptions struct {
	Token         string
	ExpiresAt     time.Time
	OpensAt       time.Time
	HasPassword   bool
	GuestComments bool
}

type LinkUpdate struct {
	ExpiresAt     time.Time
	OpensAt       time.Time
	Password      string
	ClearPassword bool
	GuestComments bool
}

func (s *Service) PublicLinkOptions(ctx context.Context, u auth.User, id string) (LinkOptions, error) {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return LinkOptions{}, err
	}
	var o LinkOptions
	var exp, opens sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT token, expires_at, opens_at, password_hash IS NOT NULL, guest_comments FROM page_links WHERE page_id = ?`, id).
		Scan(&o.Token, &exp, &opens, &o.HasPassword, &o.GuestComments)
	if errors.Is(err, sql.ErrNoRows) {
		return LinkOptions{}, nil
	}
	o.ExpiresAt, o.OpensAt = linkTime(exp), linkTime(s.stillAhead(opens))
	return o, err
}

func (s *Service) stillAhead(at sql.NullInt64) sql.NullInt64 {
	if at.Int64 <= s.now().Unix() {
		return sql.NullInt64{}
	}
	return at
}

func (s *Service) SetPublicLinkOptions(ctx context.Context, u auth.User, id string, up LinkUpdate) error {
	return s.changeLinkOptions(ctx, u, id, up.Password, up.ClearPassword, nil, func(LinkOptions) LinkUpdate { return up })
}

func (s *Service) changeLinkOptions(ctx context.Context, u auth.User, id, newPassword string, clearPassword bool, turnOn func() error, next func(cur LinkOptions) LinkUpdate) error {
	page, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return err
	}
	if turnOn != nil && page.DeletedAt != nil {
		return ErrNotFound
	}
	password, set, args := "kept", "", []any{}
	if newPassword != "" {
		hash, salt, err := hashLinkPassword(newPassword)
		if err != nil {
			return err
		}
		password, set, args = "set", ", password_hash = ?, password_salt = ?, password_iter = ?", []any{hash, salt, linkPasswordIter}
	} else if clearPassword {
		password, set = "cleared", ", password_hash = NULL, password_salt = NULL, password_iter = 0"
	}
	if turnOn != nil {
		if err := turnOn(); err != nil {
			return err
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := StillOwner(ctx, tx, id, u.ID); err != nil {
		return err
	}
	var added bool
	if turnOn != nil {
		if _, added, err = s.turnLinkOn(ctx, tx, id); err != nil {
			return err
		}
	}
	var cur LinkOptions
	var oldExp, oldOpens sql.NullInt64
	var gen int64
	err = tx.QueryRowContext(ctx, `SELECT expires_at, opens_at, gen, guest_comments FROM page_links WHERE page_id = ?`, id).Scan(&oldExp, &oldOpens, &gen, &cur.GuestComments)
	if errors.Is(err, sql.ErrNoRows) {
		return errLinkOff
	}
	if err != nil {
		return err
	}
	cur.ExpiresAt, cur.OpensAt = linkTime(oldExp), linkTime(s.stillAhead(oldOpens))
	up := next(cur)
	exp, opens := linkSeconds(up.ExpiresAt), linkSeconds(up.OpensAt)
	if err := s.checkLinkTimes(exp, opens, oldExp, oldOpens); err != nil {
		return err
	}
	opens, oldOpens = s.stillAhead(opens), s.stillAhead(oldOpens)
	if password != "kept" || oldExp != exp || oldOpens != opens {
		if gen, err = newLinkGen(); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE page_links SET expires_at = ?, opens_at = ?, guest_comments = ?, gen = ?`+set+` WHERE page_id = ?`,
		slices.Concat([]any{exp, opens, up.GuestComments, gen}, args, []any{id})...); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.accessChanged(id)
	if added {
		s.audit(ctx, u.ID, "public_link_on", id, nil)
		if password == "kept" && exp == oldExp && opens == oldOpens && up.GuestComments == cur.GuestComments {
			return nil
		}
	}
	details := map[string]any{"password": password, "guest_comments": up.GuestComments}
	if exp.Valid {
		details["expires_at"] = time.Unix(exp.Int64, 0).UTC().Format(time.RFC3339)
	}
	if opens.Valid {
		details["opens_at"] = time.Unix(opens.Int64, 0).UTC().Format(time.RFC3339)
	}
	s.audit(ctx, u.ID, "public_link_options", id, details)
	return nil
}

func (s *Service) checkLinkTimes(exp, opens, oldExp, oldOpens sql.NullInt64) error {
	last := s.now().AddDate(linkYears, 0, 1).Unix()
	switch newExp, newOpens := exp.Valid && exp != oldExp, opens.Valid && opens != oldOpens; {
	case newExp && exp.Int64 <= s.now().Unix():
		return fmt.Errorf("%w: ngày hết hạn phải ở tương lai", ErrInvalid)
	case newExp && exp.Int64 > last:
		return fmt.Errorf("%w: ngày hết hạn phải trong vòng %d năm tới", ErrInvalid, linkYears)
	case newOpens && !s.stillAhead(opens).Valid:
		return fmt.Errorf("%w: giờ mở phải ở tương lai", ErrInvalid)
	case newOpens && opens.Int64 > last:
		return fmt.Errorf("%w: giờ mở phải trong vòng %d năm tới", ErrInvalid, linkYears)
	case (newExp || newOpens) && exp.Valid && opens.Valid && opens.Int64 >= exp.Int64:
		return fmt.Errorf("%w: giờ mở phải trước khi liên kết hết hạn", ErrInvalid)
	}
	return nil
}

func hashLinkPassword(password string) (hash, salt []byte, err error) {
	if n := utf8.RuneCountInString(password); n < minLinkPasswordRunes || n > maxLinkPasswordRunes {
		return nil, nil, fmt.Errorf("%w: mật khẩu dài %d–%d ký tự", ErrInvalid, minLinkPasswordRunes, maxLinkPasswordRunes)
	}
	salt = make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, nil, err
	}
	hash, err = pbkdf2.Key(sha256.New, password, salt, linkPasswordIter, 32)
	return hash, salt, err
}

func linkTime(at sql.NullInt64) time.Time {
	if !at.Valid {
		return time.Time{}
	}
	return time.Unix(at.Int64, 0)
}

func linkSeconds(at time.Time) sql.NullInt64 {
	if at.IsZero() {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: at.Unix(), Valid: true}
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
// OpensAt is an RFC 3339 time, or "" to open the link now.
type LinkPatch struct {
	Expires       *string
	OpensAt       *string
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

func linkOpening(at string) (time.Time, error) {
	if at == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		return time.Time{}, fmt.Errorf("%w: giờ mở không hợp lệ", ErrInvalid)
	}
	return t, nil
}

// LinkReopens tells whether a change lets visitors in who are kept out now: a last day of expires that makes an expired
// link work again, or an opening time of opens before the one a link waits for. nil keeps a value and "" removes it.
func (s *Service) LinkReopens(ctx context.Context, u auth.User, id string, expires, opens *string) (bool, error) {
	cur, err := s.PublicLinkOptions(ctx, u, id)
	if err != nil || cur.Token == "" {
		return false, err
	}
	if opens != nil {
		at, err := linkOpening(*opens)
		if err != nil {
			return false, err
		}
		if at.Before(cur.OpensAt) {
			return true, nil
		}
	}
	if expires == nil || cur.ExpiresAt.IsZero() || cur.ExpiresAt.After(s.now()) {
		return false, nil
	}
	if *expires == "" {
		return true, nil
	}
	until, err := LinkExpiryDay(*expires)
	return err == nil && until.After(s.now()), err
}

func (s *Service) PatchPublicLinkOptions(ctx context.Context, u auth.User, id string, p LinkPatch) (LinkOptions, error) {
	return s.patchLink(ctx, u, id, p, nil)
}

// EnablePublicLinkWith turns the link on together with the options of p, or changes nothing. ask runs right before the
// write, once a new password is hashed, and its error stops the change.
func (s *Service) EnablePublicLinkWith(ctx context.Context, u auth.User, id string, p LinkPatch, ask func() error) (LinkOptions, error) {
	return s.patchLink(ctx, u, id, p, ask)
}

func (s *Service) patchLink(ctx context.Context, u auth.User, id string, p LinkPatch, turnOn func() error) (LinkOptions, error) {
	var until, opens time.Time
	var err error
	if p.Expires != nil && *p.Expires != "" {
		if until, err = LinkExpiryDay(*p.Expires); err != nil {
			return LinkOptions{}, err
		}
	}
	if p.OpensAt != nil {
		if opens, err = linkOpening(*p.OpensAt); err != nil {
			return LinkOptions{}, err
		}
	}
	err = s.changeLinkOptions(ctx, u, id, p.Password, p.ClearPassword, turnOn, func(cur LinkOptions) LinkUpdate {
		up := LinkUpdate{ExpiresAt: cur.ExpiresAt, OpensAt: cur.OpensAt, GuestComments: cur.GuestComments}
		if p.Expires != nil {
			up.ExpiresAt = until
		}
		if p.OpensAt != nil {
			up.OpensAt = opens
		}
		if p.GuestComments != nil {
			up.GuestComments = *p.GuestComments
		}
		return up
	})
	if err != nil {
		return LinkOptions{}, err
	}
	o, err := s.PublicLinkOptions(ctx, u, id)
	if err == nil && o.Token == "" {
		return LinkOptions{}, errLinkOff
	}
	return o, err
}
