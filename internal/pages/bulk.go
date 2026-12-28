package pages

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"teampages/internal/auth"
)

// MaxBulk is how many pages one batch may name.
const MaxBulk = 100

// ErrHasRole means that the page is already shared with that person or group at the wanted role or a higher one.
var ErrHasRole = errors.New("already shared")

// ShareTarget is whom a batch shares with: the group when Group is set, else the member with Email.
type ShareTarget struct {
	Email string
	Group int64
}

// Beyond is the part of e on pages other than ids, nil when there is none.
func (e *AudienceError) Beyond(ids []string) *AudienceError {
	rest := map[grantKey]int{}
	if e != nil {
		for k, r := range e.gains {
			if !slices.Contains(ids, k.page) {
				rest[k] = r
			}
		}
	}
	return audienceOf(rest)
}

// PageIDs lists the pages that would open to more people.
func (e *AudienceError) PageIDs() []string {
	var out []string
	for k := range e.gains {
		out = append(out, k.page)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// Includes tells whether the user would gain access to the page, or a higher role on it.
func (e *AudienceError) Includes(page string, user int64) bool {
	return e != nil && e.gains[grantKey{page, user}] > 0
}

// Allows returns g, what a change would open, unless all of it is part of e.
func (e *AudienceError) Allows(g *AudienceError) error {
	if g == nil {
		return nil
	}
	for k, r := range g.gains {
		if e == nil || r > e.gains[k] {
			return g
		}
	}
	return nil
}

const newcomer = -1

var previewTime = time.Second

func (s *Service) restored(ctx context.Context, u auth.User, ps []Page) (*AudienceError, error) {
	byPage, err := s.prepared(ctx, pageAudience)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var ids []string
	var changes []func(*sql.Tx) error
	for _, p := range ps {
		if p.DeletedAt == nil {
			continue
		}
		step := restoreStep(ctx, p)
		err := step.start(ctx, tx, u.ID)
		if errors.Is(err, ErrForbidden) {
			continue
		}
		if err != nil {
			return nil, err
		}
		ids, changes = append(ids, step.id), append(changes, step.change)
	}
	before, err := audience(ctx, tx, byPage, ids...)
	if err != nil {
		return nil, err
	}
	for _, change := range changes {
		if err := change(tx); err != nil {
			return nil, err
		}
	}
	after, err := audience(ctx, tx, byPage, ids...)
	if err != nil {
		return nil, err
	}
	return growth(before, after), nil
}

func inTime(ctx context.Context, look func(context.Context) (*AudienceError, error)) (*AudienceError, error) {
	limited, cancel := context.WithTimeout(ctx, previewTime)
	defer cancel()
	g, err := look(limited)
	if err != nil && ctx.Err() == nil && limited.Err() != nil {
		return nil, fmt.Errorf("%w: các trang này có quá nhiều trang con hoặc người xem để kiểm tra trong một lần, hãy chọn ít trang hơn", ErrInvalid)
	}
	return g, err
}

func (s *Service) owned(ctx context.Context, u auth.User, ids []string) ([]Page, error) {
	var out []Page
	for _, id := range ids {
		p, err := s.authorize(ctx, u, id, RoleOwner)
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// PreviewShare tells what ShareWithin on all of ids would open, and changes nothing. Pages u does not own are left out. A
// member who has never signed in counts as well.
func (s *Service) PreviewShare(ctx context.Context, u auth.User, ids []string, to ShareTarget, r Role) (*AudienceError, error) {
	ps, err := s.owned(ctx, u, ids)
	if err != nil {
		return nil, err
	}
	return inTime(ctx, func(ctx context.Context) (*AudienceError, error) {
		reached, err := s.inheritingFrom(ctx, ps)
		if err != nil {
			return nil, err
		}
		people, err := s.reachedBy(ctx, to)
		if err != nil {
			return nil, err
		}
		byPage, err := s.prepared(ctx, pageAudience)
		if err != nil {
			return nil, err
		}
		now, err := grantsOn(ctx, byPage, reached)
		if err != nil {
			return nil, err
		}
		gains := map[grantKey]int{}
		for _, page := range reached {
			for _, user := range people {
				if k := (grantKey{page, user}); now[k] < int(r) {
					gains[k] = int(r)
				}
			}
		}
		return audienceOf(gains), nil
	})
}

func (s *Service) reachedBy(ctx context.Context, to ShareTarget) ([]int64, error) {
	if to.Group == 0 {
		u, err := s.users.UserByEmail(ctx, to.Email)
		if errors.Is(err, sql.ErrNoRows) {
			return []int64{newcomer}, nil
		}
		return []int64{u.ID}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT user_id FROM user_group_members
		WHERE group_id = ? AND user_id NOT IN (SELECT user_id FROM guest_users)`, to.Group)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// inheritingFrom lists ps and every page that inherits access from one of them.
func (s *Service) inheritingFrom(ctx context.Context, ps []Page) ([]string, error) {
	ids := make([]string, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	return s.pageIDs(ctx, `WITH RECURSIVE sub(id, depth) AS (SELECT value, 0 FROM json_each(?)
		UNION SELECT c.id, sub.depth + 1 FROM sub JOIN pages p ON p.id = sub.id JOIN pages c ON c.parent_id = p.id
			WHERE c.inherit_access = 1 AND p.deleted_at IS NULL AND c.deleted_at IS NULL AND sub.depth < 20)
		SELECT DISTINCT id FROM sub`, string(list))
}

// PreviewRestore is PreviewShare for bringing pages back from the trash with RestoreIf.
func (s *Service) PreviewRestore(ctx context.Context, u auth.User, ids []string) (*AudienceError, error) {
	ps, err := s.owned(ctx, u, ids)
	if err != nil {
		return nil, err
	}
	return inTime(ctx, func(ctx context.Context) (*AudienceError, error) { return s.restored(ctx, u, ps) })
}

// ShareWithin shares a page the user owns, unless that opens more than allowed or would not raise the role given before.
func (s *Service) ShareWithin(ctx context.Context, u auth.User, id string, to ShareTarget, r Role, allowed *AudienceError) error {
	raise := raisesRole(ctx, id, to, r)
	if to.Group != 0 {
		return s.shareGroup(ctx, u, id, to.Group, r, allowed.Allows, raise)
	}
	return s.share(ctx, u, id, to.Email, r, allowed.Allows, raise)
}

func shareWith(ctx context.Context, id string, to ShareTarget, r Role, added *int64) func(*sql.Tx) error {
	table, column, who := "page_shares", "email", any(auth.NormalizeEmail(to.Email))
	if to.Group != 0 {
		table, column, who = "page_group_shares", "group_id", to.Group
	}
	return func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO `+table+`(page_id, `+column+`, role) VALUES (?, ?, ?)
			ON CONFLICT(page_id, `+column+`) DO NOTHING`, id, who, r.String())
		if err != nil {
			return err
		}
		if *added, err = res.RowsAffected(); err != nil || *added > 0 {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE `+table+` SET role = ? WHERE page_id = ? AND `+column+` = ?`, r.String(), id, who)
		return err
	}
}

func raisesRole(ctx context.Context, id string, to ShareTarget, r Role) func(*sql.Tx) error {
	query, who := `SELECT role FROM page_shares WHERE page_id = ? AND email = ?`, any(auth.NormalizeEmail(to.Email))
	if to.Group != 0 {
		query, who = `SELECT role FROM page_group_shares WHERE page_id = ? AND group_id = ?`, to.Group
	}
	return func(tx *sql.Tx) error {
		var now sql.NullString
		if err := tx.QueryRowContext(ctx, query, id, who).Scan(&now); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if roleOrNone(now) >= r {
			return ErrHasRole
		}
		return nil
	}
}

// Batch is what one person's changes to several pages gave others: the pages newly shared with each email, and the
// subpages that opened to more people through a page above them, by owner.
type Batch struct {
	Actor  auth.User
	Shared map[string][]string
	Opened map[int64][]string
}

type batchKey struct{}

func batchIn(ctx context.Context) *Batch {
	b, _ := ctx.Value(batchKey{}).(*Batch)
	return b
}

// OnBatch registers fn to run once after Together, instead of what OnShare and OnSubpageOpened registered.
func (s *Service) OnBatch(fn func(Batch)) { s.onBatch = fn }

// Together runs changes made with the context it hands out, one after another, and announces them once.
func (s *Service) Together(ctx context.Context, actor auth.User, do func(ctx context.Context)) {
	b := &Batch{Actor: actor, Shared: map[string][]string{}, Opened: map[int64][]string{}}
	do(context.WithValue(ctx, batchKey{}, b))
	if s.onBatch != nil && len(b.Shared)+len(b.Opened) > 0 {
		s.onBatch(*b)
	}
}

func (s *Service) shared(ctx context.Context, id string, actor auth.User, email string) {
	if b := batchIn(ctx); b != nil {
		b.Shared[email] = append(b.Shared[email], id)
	} else if s.onShare != nil {
		s.onShare(id, actor, email)
	}
}

// CheckTag tells whether tag is one tag that a page may have.
func CheckTag(tag string) error {
	if normalizeTag(tag) == "" {
		return errNoTag
	}
	_, err := cleanTags([]string{tag})
	return err
}
