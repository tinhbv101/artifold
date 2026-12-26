package pages

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
)

// FreshnessMonths are the intervals after which a page may be reviewed again.
var FreshnessMonths = []int{1, 3, 6, 12}

const outdatedExpr = `(p.deleted_at IS NULL AND EXISTS (SELECT 1 FROM page_freshness x WHERE x.page_id = p.id AND x.due_day <> '' AND x.due_day <= ?))`

// FreshnessPlan names the person in charge of a page and when to look at it again: every Months, or once on Day.
type FreshnessPlan struct {
	Person string
	Months int
	Day    string
}

// Freshness is a page's review day, once Planned. PersonID is the owner, with Replaced set, while the chosen person cannot
// open the page, and 0 when the owner is no member either. Due is empty after the only fixed day was confirmed.
type Freshness struct {
	Planned             bool
	PersonID            int64
	Person, PersonEmail string
	Replaced            bool
	Months              int
	Due                 string
	CheckedBy           string
	CheckedAt           time.Time
	CanEdit, CanConfirm bool
}

// OnReviewDay registers fn to tell the person in charge that a page's review day has come; when it fails, it is tried again.
func (s *Service) OnReviewDay(fn func(pageID string, userID int64) error) { s.onReviewDay = fn }

func addMonths(d time.Time, n int) time.Time {
	first := time.Date(d.Year(), d.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	return first.AddDate(0, 0, min(d.Day(), first.AddDate(0, 1, -1).Day())-1)
}

func (s *Service) nextReviewDay(months int) string {
	if months == 0 {
		return ""
	}
	return addMonths(s.now().Local(), months).Format(time.DateOnly)
}

// SetFreshness sets the person in charge and the interval or day. Saving the same interval again keeps the current day.
func (s *Service) SetFreshness(ctx context.Context, u auth.User, id string, plan FreshnessPlan) error {
	if _, err := s.readPage(ctx, u, id, RoleEdit); err != nil {
		return err
	}
	due, err := s.validDue(plan.Day)
	if err != nil {
		return err
	}
	if (plan.Months == 0) == (due == "") || plan.Months != 0 && !slices.Contains(FreshnessMonths, plan.Months) {
		return i18n.Wrap(ErrInvalid, "hãy chọn 1, 3, 6 hoặc 12 tháng, hoặc một ngày")
	}
	members, err := s.pageMembers(ctx, id)
	if err != nil {
		return err
	}
	at := slices.IndexFunc(members, func(p Reader) bool { return p.Email == auth.NormalizeEmail(plan.Person) })
	if at < 0 {
		return i18n.Wrap(ErrInvalid, "người phụ trách phải là thành viên mở được trang này")
	}
	if due == "" {
		due = s.nextReviewDay(plan.Months)
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO page_freshness(page_id, person_id, months, due_day) VALUES (?, ?, ?, ?)
		ON CONFLICT(page_id) DO UPDATE SET person_id = excluded.person_id, months = excluded.months,
			due_day = CASE WHEN excluded.months > 0 AND months = excluded.months THEN due_day ELSE excluded.due_day END,
			told_day = CASE WHEN person_id = excluded.person_id THEN told_day ELSE '' END`, id, members[at].ID, plan.Months, due); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "freshness_set", id, map[string]any{"person": members[at].Email, "months": plan.Months, "day": strings.TrimSpace(plan.Day)})
	return nil
}

// ClearFreshness ends the reviews of a page.
func (s *Service) ClearFreshness(ctx context.Context, u auth.User, id string) error {
	if _, err := s.readPage(ctx, u, id, RoleEdit); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM page_freshness WHERE page_id = ?`, id); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "freshness_clear", id, nil)
	return nil
}

const chargedPlan = `(WITH readers(id) AS (` + pageReaders + `)
	SELECT f.*, CASE WHEN f.person_id IN readers THEN f.person_id WHEN p.owner_id IN readers THEN p.owner_id ELSE 0 END AS charged
	FROM page_freshness f JOIN pages p ON p.id = f.page_id WHERE f.page_id = ?) x`

// FreshnessOf returns the review day of a page u can open.
func (s *Service) FreshnessOf(ctx context.Context, u auth.User, id string) (Freshness, error) {
	p, err := s.readPage(ctx, u, id, RoleView)
	if err != nil {
		return Freshness{}, err
	}
	f := Freshness{CanEdit: p.MyRole >= RoleEdit}
	var checked, chosen int64
	err = s.db.QueryRowContext(ctx, `SELECT x.charged, COALESCE(NULLIF(k.name, ''), k.email, ''), COALESCE(k.email, ''), x.person_id, x.months, x.due_day, x.checked_at,
			COALESCE(NULLIF(c.name, ''), c.email, '')
		FROM `+chargedPlan+` LEFT JOIN users k ON k.id = x.charged LEFT JOIN users c ON c.id = x.checked_by`, id, s.users.AdminEmail(), id).
		Scan(&f.PersonID, &f.Person, &f.PersonEmail, &chosen, &f.Months, &f.Due, &checked, &f.CheckedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return f, nil
	}
	f.Planned, f.Replaced, f.CheckedAt = true, f.PersonID != chosen, unixTime(checked)
	f.CanConfirm = f.CanEdit || f.PersonID == u.ID
	return f, err
}

// FreshnessPeople lists the members an editor may put in charge.
func (s *Service) FreshnessPeople(ctx context.Context, u auth.User, id string) ([]Reader, error) {
	if _, err := s.readPage(ctx, u, id, RoleEdit); err != nil {
		return nil, err
	}
	return s.pageMembers(ctx, id)
}

// ConfirmFreshness says that the content is still right: the next interval starts today. A fixed day that has come has no next one.
func (s *Service) ConfirmFreshness(ctx context.Context, u auth.User, id string) error {
	f, err := s.FreshnessOf(ctx, u, id)
	if err != nil {
		return err
	}
	if !f.Planned {
		return ErrNotFound
	}
	if !f.CanConfirm {
		return ErrForbidden
	}
	next := s.nextReviewDay(f.Months)
	if f.Months == 0 && f.Due > s.today() {
		next = f.Due
	}
	if _, err := s.db.ExecContext(ctx, `UPDATE page_freshness SET due_day = ?, told_day = '', checked_by = ?, checked_at = ? WHERE page_id = ?`,
		next, u.ID, s.now().Unix(), id); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "freshness_confirm", id, nil)
	return nil
}

// ReviewDayQuery picks review days; empty fields do not filter, From and To are days, both included.
type ReviewDayQuery struct {
	Page, From, To string
	// Mine leaves only the days u is in charge of.
	Mine bool
}

// ReviewDay is the planned review of a page; Mine says that u is in charge.
type ReviewDay struct {
	PageID, PageTitle, Day string
	Mine                   bool
}

const (
	maxReviewDays = 2000
	readerOfPage  = `EXISTS (SELECT 1 FROM page_access a JOIN users m ON m.id = a.user_id WHERE a.page_id = p.id AND a.user_id = %s
		AND (m.email = ?2 OR m.email IN (SELECT email FROM allowed_emails)))`
)

// ReviewDays lists the planned reviews of the pages u can open, the nearest day first. A guest has none.
func (s *Service) ReviewDays(ctx context.Context, u auth.User, q ReviewDayQuery) ([]ReviewDay, error) {
	if u.External {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT * FROM (SELECT p.id, p.title, f.due_day, CASE WHEN `+fmt.Sprintf(readerOfPage, "f.person_id")+` THEN f.person_id = ?1
			WHEN `+fmt.Sprintf(readerOfPage, "p.owner_id")+` THEN p.owner_id = ?1 ELSE 0 END AS mine
		FROM page_freshness f JOIN pages p ON p.id = f.page_id
		WHERE f.due_day <> '' AND p.deleted_at IS NULL AND (?3 = '' OR p.id = ?3) AND (?4 = '' OR f.due_day >= ?4) AND (?5 = '' OR f.due_day <= ?5)
			AND (NOT ?6 OR ?1 IN (f.person_id, p.owner_id)) AND p.id IN (SELECT page_id FROM page_access WHERE user_id = ?1))
		WHERE mine OR NOT ?6 ORDER BY due_day, id LIMIT ?7`, u.ID, s.users.AdminEmail(), q.Page, q.From, q.To, q.Mine, maxReviewDays+1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewDay
	for rows.Next() {
		var d ReviewDay
		if err := rows.Scan(&d.PageID, &d.PageTitle, &d.Day, &d.Mine); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

type dueReview struct {
	page, day string
}

// SweepFreshness tells the person in charge once for each review day that has come, and an owner who stands in later.
// While neither is a member it waits.
func (s *Service) SweepFreshness(ctx context.Context) error {
	if s.onReviewDay == nil || s.now().Local().Hour() < noticeHour {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT f.page_id, f.due_day FROM page_freshness f JOIN pages p ON p.id = f.page_id
		WHERE f.due_day <> '' AND f.due_day <= ? AND p.deleted_at IS NULL`, s.today())
	if err != nil {
		return err
	}
	var due []dueReview
	for rows.Next() {
		var d dueReview
		if err := rows.Scan(&d.page, &d.day); err != nil {
			rows.Close()
			return err
		}
		due = append(due, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var untold []error
	for _, d := range due {
		var person int64
		err := s.db.QueryRowContext(ctx, `SELECT x.charged FROM `+chargedPlan+` WHERE x.charged <> 0 AND x.due_day = ?
			AND (x.told_day <> x.due_day OR x.charged <> x.person_id AND x.charged <> x.told_id)`,
			d.page, s.users.AdminEmail(), d.page, d.day).Scan(&person)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if err := s.onReviewDay(d.page, person); err != nil {
			untold = append(untold, err)
			continue
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE page_freshness SET told_day = due_day, told_id = ? WHERE page_id = ? AND due_day = ?`, person, d.page, d.day); err != nil {
			return err
		}
	}
	return errors.Join(untold...)
}
