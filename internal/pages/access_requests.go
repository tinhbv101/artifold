package pages

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/i18n"
)

const (
	maxAccessNote     = 500
	maxAccessAsks     = 20
	maxAccessList     = 200
	accessAskWindow   = 24 * time.Hour
	accessRefusalWait = 7 * 24 * time.Hour
	accessRequestTTL  = 30 * 24 * time.Hour
	pageIDLength      = 36
)

// ErrRequestClosed means a request for access was already decided, or its asker has access or left the team.
var ErrRequestClosed = errors.New("access request closed")

// AccessRequest is a member's open request to view a page they cannot see. Note is untrusted text.
type AccessRequest struct {
	ID                int64
	PageID, PageTitle string
	UserID            int64
	Name, Email, Note string
	CreatedAt         time.Time
}

// OnAccessRequest registers fn to run for each open request that its page's owner was not told about yet; after an error
// it runs again at the next sweep.
func (s *Service) OnAccessRequest(fn func(r AccessRequest, ownerID int64) error) {
	s.onAccessRequest = fn
}

func accessNote(note string) (string, error) {
	note = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return -1
		}
		return r
	}, strings.ToValidUTF8(note, "")))
	if utf8.RuneCountInString(note) > maxAccessNote {
		return "", i18n.Wrap(ErrInvalid, "lời nhắn dài tối đa {0} ký tự", maxAccessNote)
	}
	return note, nil
}

// AskAccess records that u, a member, asks to view a page. The result never tells whether the page exists, nor whether
// the request was dropped because of the daily limit, an open request or a refusal in the last week.
func (s *Service) AskAccess(ctx context.Context, u auth.User, id, note string) error {
	if u.External {
		return ErrNotFound
	}
	note, err := accessNote(note)
	if err != nil {
		return err
	}
	if _, err := s.authorize(ctx, u, id, RoleView); !errors.Is(err, ErrNotFound) {
		return err
	}
	if len(id) != pageIDLength {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := s.now()
	var others int
	if err := tx.QueryRowContext(ctx, `SELECT count(DISTINCT page_id) FROM access_requests WHERE user_id = ? AND page_id <> ? AND asked_at > ?`,
		u.ID, id, now.Add(-accessAskWindow).Unix()).Scan(&others); err != nil || others >= maxAccessAsks {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE access_requests SET asked_at = ?1, note = CASE WHEN state = 'open' AND ?2 <> '' THEN ?2 ELSE note END
		WHERE page_id = ?3 AND user_id = ?4 AND (state = 'open' OR state = 'refused' AND closed_at > ?5)`,
		now.Unix(), note, id, u.ID, now.Add(-accessRefusalWait).Unix())
	if err != nil {
		return err
	}
	known, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if known == 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO access_requests(page_id, user_id, note, created_at, asked_at) VALUES (?1, ?2, ?3, ?4, ?4)`,
			id, u.ID, note, now.Unix()); err != nil {
			return err
		}
	}
	return tx.Commit()
}

const accessRequestSelect = `SELECT r.id, r.page_id, p.title, r.user_id, u.name, u.email, r.note, r.created_at, p.owner_id, COALESCE(r.told_user_id, 0)
	FROM access_requests r JOIN pages p ON p.id = r.page_id JOIN users u ON u.id = r.user_id
	WHERE r.state = 'open' AND p.deleted_at IS NULL`

type openRequest struct {
	AccessRequest
	owner, told int64
}

func (s *Service) openRequests(ctx context.Context, query string, args ...any) ([]openRequest, error) {
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []openRequest
	for rows.Next() {
		var r openRequest
		var created int64
		if err := rows.Scan(&r.ID, &r.PageID, &r.PageTitle, &r.UserID, &r.Name, &r.Email, &r.Note, &created, &r.owner, &r.told); err != nil {
			return nil, err
		}
		r.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

const accessRank = `SELECT COALESCE(max(rank), 0) FROM page_access WHERE page_id = ? AND user_id = ?`

// settled reports whether a request needs no decision any more: its asker can view the page or is not a member.
func (s *Service) settled(ctx context.Context, r AccessRequest) (bool, error) {
	member, err := s.users.IsAllowed(ctx, r.Email)
	if err != nil || !member {
		return !member, err
	}
	st, err := s.prepared(ctx, accessRank)
	if err != nil {
		return false, err
	}
	var rank Role
	err = st.QueryRowContext(ctx, r.PageID, r.UserID).Scan(&rank)
	return rank > RoleNone, err
}

// AccessRequests lists open requests on the untrashed pages u owns, newest first; pageID "" means all of them.
func (s *Service) AccessRequests(ctx context.Context, u auth.User, pageID string) ([]AccessRequest, error) {
	if u.External {
		return nil, nil
	}
	open, err := s.openRequests(ctx, accessRequestSelect+` AND p.owner_id = ?1 AND (?2 = '' OR r.page_id = ?2) ORDER BY r.id DESC LIMIT ?3`,
		u.ID, pageID, maxAccessList)
	if err != nil {
		return nil, err
	}
	var out []AccessRequest
	for _, r := range open {
		done, err := s.settled(ctx, r.AccessRequest)
		if err != nil {
			return nil, err
		}
		if !done {
			out = append(out, r.AccessRequest)
		}
	}
	return out, nil
}

// DecideAccess grants view or edit through the same code as SetShare, or refuses with RoleNone. Only the owner the page
// has now may decide; for anyone else the request does not exist.
func (s *Service) DecideAccess(ctx context.Context, u auth.User, requestID int64, role Role) error {
	if role < RoleNone || role > RoleEdit {
		return i18n.Wrap(ErrInvalid, "quyết định không hợp lệ")
	}
	r, state := AccessRequest{ID: requestID}, ""
	err := s.db.QueryRowContext(ctx, `SELECT r.page_id, r.user_id, u.email, r.state FROM access_requests r JOIN users u ON u.id = r.user_id
		WHERE r.id = ?`, requestID).Scan(&r.PageID, &r.UserID, &r.Email, &state)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	p, err := s.authorize(ctx, u, r.PageID, RoleView)
	if err != nil {
		return err
	}
	if p.MyRole != RoleOwner || p.DeletedAt != nil {
		return ErrNotFound
	}
	member, err := s.users.IsAllowed(ctx, r.Email)
	if err != nil {
		return err
	}
	if state != "open" || !member {
		return ErrRequestClosed
	}
	if role == RoleNone {
		if err := s.closeRequest(ctx, s.db, r, u.ID, "refused"); err != nil {
			return err
		}
		s.audit(ctx, u.ID, "access_refuse", r.PageID, map[string]any{"email": r.Email})
		return nil
	}
	return s.share(ctx, u, r.PageID, r.Email, role, nil, func(tx *sql.Tx) error {
		if err := s.closeRequest(ctx, tx, r, u.ID, "granted"); err != nil {
			return err
		}
		var rank Role
		if err := tx.QueryRowContext(ctx, accessRank, r.PageID, r.UserID).Scan(&rank); err != nil {
			return err
		}
		if rank >= role {
			return ErrRequestClosed
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM page_watch WHERE page_id = ? AND user_id = ? AND mode = 'mute'`, r.PageID, r.UserID)
		return err
	})
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Service) closeRequest(ctx context.Context, db execer, r AccessRequest, ownerID int64, state string) error {
	res, err := db.ExecContext(ctx, `UPDATE access_requests SET state = ?, closed_at = ? WHERE id = ? AND state = 'open'
		AND EXISTS (SELECT 1 FROM pages p WHERE p.id = page_id AND p.owner_id = ? AND p.deleted_at IS NULL)`, state, s.now().Unix(), r.ID, ownerID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = ErrRequestClosed
	}
	return err
}

// SweepAccessRequests closes requests that need no decision any more and tells owners about new ones. It runs apart from
// AskAccess, so the asker cannot time whether someone was told.
func (s *Service) SweepAccessRequests(ctx context.Context) error {
	open, err := s.openRequests(ctx, accessRequestSelect+` ORDER BY r.id`)
	if err != nil {
		return err
	}
	var untold []error
	for _, r := range open {
		done, err := s.settled(ctx, r.AccessRequest)
		if err != nil {
			return err
		}
		if done {
			err = s.closeRequest(ctx, s.db, r.AccessRequest, r.owner, "closed")
		} else if r.told != r.owner && s.onAccessRequest != nil {
			if err := s.onAccessRequest(r.AccessRequest, r.owner); err != nil {
				untold = append(untold, err)
				continue
			}
			_, err = s.db.ExecContext(ctx, `UPDATE access_requests SET told_user_id = ? WHERE id = ?`, r.owner, r.ID)
		}
		if err != nil && !errors.Is(err, ErrRequestClosed) {
			return err
		}
	}
	return errors.Join(untold...)
}

// PurgeAccessRequests deletes requests closed, or first sent, more than 30 days ago, whether or not their page exists.
// It keeps those asked for within the daily limit's window, which still count.
func (s *Service) PurgeAccessRequests(ctx context.Context) error {
	now := s.now()
	_, err := s.db.ExecContext(ctx, `DELETE FROM access_requests WHERE COALESCE(closed_at, created_at) < ? AND asked_at <= ?`,
		now.Add(-accessRequestTTL).Unix(), now.Add(-accessAskWindow).Unix())
	return err
}

// Who is the name to show for the asker.
func (r AccessRequest) Who() string { return cmp.Or(r.Name, r.Email) }
