package pages

import (
	"context"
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
	ReviewDraft    = "draft"
	ReviewPending  = "pending"
	ReviewChanges  = "changes"
	ReviewApproved = "approved"

	DecisionPending  = "pending"
	DecisionApproved = "approved"
	DecisionChanges  = "changes"

	ReviewEventRequest  = "request"
	ReviewEventDecision = "decision"

	maxReviewers        = 5
	maxReviewNoteRunes  = 2000
	reviewStatusExpr    = `COALESCE((SELECT r.status FROM review_rounds r WHERE r.page_id = p.id ORDER BY r.round DESC LIMIT 1), 'draft')`
	auditReviewRequest  = "review_request"
	auditReviewDecision = "review_decide"
)

// ReviewStatuses lists every status with its UI label, in display order.
var ReviewStatuses = []struct{ Key, Label string }{
	{ReviewDraft, "Nháp"},
	{ReviewPending, "Chờ duyệt"},
	{ReviewChanges, "Cần sửa"},
	{ReviewApproved, "Đã duyệt"},
}

func ReviewLabel(status string) string {
	for _, s := range ReviewStatuses {
		if s.Key == status {
			return s.Label
		}
	}
	return status
}

func validReviewStatus(s string) bool {
	return slices.ContainsFunc(ReviewStatuses, func(r struct{ Key, Label string }) bool { return r.Key == s })
}

// ReviewStatus derives a round's status from its reviewers' decisions; a requested change outranks a pending reviewer.
func ReviewStatus(decisions []string) string {
	switch {
	case len(decisions) == 0:
		return ReviewDraft
	case slices.Contains(decisions, DecisionChanges):
		return ReviewChanges
	case slices.Contains(decisions, DecisionPending):
		return ReviewPending
	}
	return ReviewApproved
}

type Reviewer struct {
	ID             int64
	Email, Name    string
	Decision, Note string
	DecidedAt      *time.Time
}

type ReviewRound struct {
	Round                         int
	RequesterEmail, RequesterName string
	Note, Status                  string
	CreatedAt                     time.Time
	Reviewers                     []Reviewer
}

// Review is a page's review state for one viewer; Rounds are newest first.
type Review struct {
	Status                string
	Rounds                []ReviewRound
	CanRequest, CanDecide bool
}

func (r Review) Label() string { return ReviewLabel(r.Status) }

// ReviewEvent is a committed request or decision; Reviewers are the round's reviewer IDs.
type ReviewEvent struct {
	PageID      string
	Actor       auth.User
	Kind        string
	Round       int
	Reviewers   []int64
	RequesterID int64
	Decision    string
}

// OnReview registers fn to run after each committed review request or decision.
func (s *Service) OnReview(fn func(ReviewEvent)) { s.onReview = fn }

func (s *Service) reviewed(ev ReviewEvent) {
	if s.onReview != nil {
		s.onReview(ev)
	}
}

func cleanReviewNote(note string) (string, error) {
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > maxReviewNoteRunes {
		return "", fmt.Errorf("%w: a note has at most %d characters", ErrInvalid, maxReviewNoteRunes)
	}
	return note, nil
}

func (s *Service) reviewerUsers(ctx context.Context, u auth.User, id string, emails []string) ([]auth.User, error) {
	var want []string
	for _, e := range emails {
		if e = auth.NormalizeEmail(e); e != "" && !slices.Contains(want, e) {
			want = append(want, e)
		}
	}
	if len(want) == 0 || len(want) > maxReviewers {
		return nil, fmt.Errorf("%w: choose 1-%d reviewers", ErrInvalid, maxReviewers)
	}
	viewers, err := s.Viewers(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]auth.User, 0, len(want))
	for _, e := range want {
		if e == auth.NormalizeEmail(u.Email) {
			return nil, fmt.Errorf("%w: you cannot review your own request", ErrInvalid)
		}
		i := slices.IndexFunc(viewers, func(v auth.User) bool { return auth.NormalizeEmail(v.Email) == e })
		if i < 0 {
			return nil, fmt.Errorf("%w: %s cannot view this page", ErrInvalid, e)
		}
		out = append(out, viewers[i])
	}
	return out, nil
}

// RequestReview starts a new round asking 1-5 members who can view the page; owner and editors only.
func (s *Service) RequestReview(ctx context.Context, u auth.User, id string, emails []string, note string) (Review, error) {
	p, err := s.authorize(ctx, u, id, RoleEdit)
	if err != nil {
		return Review{}, err
	}
	if p.DeletedAt != nil {
		return Review{}, ErrNotFound
	}
	if note, err = cleanReviewNote(note); err != nil {
		return Review{}, err
	}
	reviewers, err := s.reviewerUsers(ctx, u, id, emails)
	if err != nil {
		return Review{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Review{}, err
	}
	defer tx.Rollback()
	var round int
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(round), 0) + 1 FROM review_rounds WHERE page_id = ?`, id).Scan(&round); err != nil {
		return Review{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO review_rounds(page_id, round, requested_by, note, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, id, round, u.ID, note, ReviewPending, s.now().Unix()); err != nil {
		return Review{}, err
	}
	ids := make([]int64, 0, len(reviewers))
	emailsOut := make([]string, 0, len(reviewers))
	for _, r := range reviewers {
		if _, err := tx.ExecContext(ctx, `INSERT INTO review_reviewers(page_id, round, reviewer_id) VALUES (?, ?, ?)`,
			id, round, r.ID); err != nil {
			return Review{}, err
		}
		ids, emailsOut = append(ids, r.ID), append(emailsOut, auth.NormalizeEmail(r.Email))
	}
	if err := tx.Commit(); err != nil {
		return Review{}, err
	}
	s.audit(ctx, u.ID, auditReviewRequest, id, map[string]any{"round": round, "reviewers": emailsOut})
	s.reviewed(ReviewEvent{PageID: id, Actor: u, Kind: ReviewEventRequest, Round: round, Reviewers: ids, RequesterID: u.ID})
	return s.reviewOf(ctx, u, p)
}

// DecideReview records the caller's decision on the latest round; only a reviewer named on it may decide.
func (s *Service) DecideReview(ctx context.Context, u auth.User, id, decision, note string) (Review, error) {
	return s.decideReview(ctx, u, id, 0, decision, note)
}

// ErrStaleRound means the decision names a review round that is no longer the latest.
var ErrStaleRound = errors.New("this review request is no longer current")

// DecideReviewRound decides the given round, refusing with ErrStaleRound once a newer round exists; the note is optional.
func (s *Service) DecideReviewRound(ctx context.Context, u auth.User, id string, round int, decision, note string) (Review, error) {
	if round < 1 {
		return Review{}, fmt.Errorf("%w: bad review round", ErrInvalid)
	}
	return s.decideReview(ctx, u, id, round, decision, note)
}

func (s *Service) decideReview(ctx context.Context, u auth.User, id string, round int, decision, note string) (Review, error) {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return Review{}, err
	}
	if p.DeletedAt != nil {
		return Review{}, ErrNotFound
	}
	if decision != DecisionApproved && decision != DecisionChanges {
		return Review{}, fmt.Errorf("%w: decision must be approved or changes", ErrInvalid)
	}
	if note, err = cleanReviewNote(note); err != nil {
		return Review{}, err
	}
	if decision == DecisionChanges && note == "" && round == 0 {
		return Review{}, fmt.Errorf("%w: say what needs changing", ErrInvalid)
	}
	ev, err := s.decide(ctx, u, id, round, decision, note)
	if err != nil {
		return Review{}, err
	}
	s.audit(ctx, u.ID, auditReviewDecision, id, map[string]any{"round": ev.Round, "decision": decision})
	s.reviewed(ev)
	return s.reviewOf(ctx, u, p)
}

func (s *Service) decide(ctx context.Context, u auth.User, id string, round int, decision, note string) (ReviewEvent, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return ReviewEvent{}, err
	}
	defer tx.Rollback()
	ev := ReviewEvent{PageID: id, Actor: u, Kind: ReviewEventDecision, Decision: decision}
	err = tx.QueryRowContext(ctx, `SELECT round, requested_by FROM review_rounds WHERE page_id = ? ORDER BY round DESC LIMIT 1`,
		id).Scan(&ev.Round, &ev.RequesterID)
	if errors.Is(err, sql.ErrNoRows) {
		return ReviewEvent{}, ErrForbidden
	}
	if err != nil {
		return ReviewEvent{}, err
	}
	if round != 0 && round != ev.Round {
		return ReviewEvent{}, ErrStaleRound
	}
	res, err := tx.ExecContext(ctx, `UPDATE review_reviewers SET decision = ?, note = ?, decided_at = ?
		WHERE page_id = ? AND round = ? AND reviewer_id = ?`, decision, note, s.now().Unix(), id, ev.Round, u.ID)
	if err != nil {
		return ReviewEvent{}, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return ReviewEvent{}, err
	}
	if n == 0 {
		return ReviewEvent{}, ErrForbidden
	}
	rows, err := tx.QueryContext(ctx, `SELECT reviewer_id, decision FROM review_reviewers WHERE page_id = ? AND round = ? ORDER BY rowid`,
		id, ev.Round)
	if err != nil {
		return ReviewEvent{}, err
	}
	var decisions []string
	for rows.Next() {
		var rid int64
		var d string
		if err := rows.Scan(&rid, &d); err != nil {
			rows.Close()
			return ReviewEvent{}, err
		}
		ev.Reviewers, decisions = append(ev.Reviewers, rid), append(decisions, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return ReviewEvent{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE review_rounds SET status = ? WHERE page_id = ? AND round = ?`,
		ReviewStatus(decisions), id, ev.Round); err != nil {
		return ReviewEvent{}, err
	}
	return ev, tx.Commit()
}

// ReviewAsk is a review request that waits for one person's decision.
type ReviewAsk struct {
	PageID, PageTitle string
	Round             int
	Requester         string
}

const maxToReview = 500

// ToReview lists the latest review requests u has not decided, on the pages u can open now, oldest first. A guest cannot decide.
func (s *Service) ToReview(ctx context.Context, u auth.User) ([]ReviewAsk, error) {
	if u.External {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.title, r.round, COALESCE(NULLIF(k.name, ''), k.email) FROM review_reviewers v
		JOIN review_rounds r ON r.page_id = v.page_id AND r.round = v.round JOIN pages p ON p.id = v.page_id JOIN users k ON k.id = r.requested_by
		WHERE v.reviewer_id = ?1 AND v.decision = ?2 AND r.round = (SELECT max(round) FROM review_rounds WHERE page_id = v.page_id)
			AND p.deleted_at IS NULL AND p.id IN (SELECT page_id FROM page_access WHERE user_id = ?1)
		ORDER BY r.created_at, p.id LIMIT ?3`, u.ID, DecisionPending, maxToReview)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewAsk
	for rows.Next() {
		var a ReviewAsk
		if err := rows.Scan(&a.PageID, &a.PageTitle, &a.Round, &a.Requester); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ReviewOf returns the page's review status and history for anyone who can view it.
func (s *Service) ReviewOf(ctx context.Context, u auth.User, id string) (Review, error) {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return Review{}, err
	}
	return s.reviewOf(ctx, u, p)
}

func (s *Service) reviewOf(ctx context.Context, u auth.User, p Page) (Review, error) {
	rounds, err := s.reviewRounds(ctx, p.ID)
	if err != nil {
		return Review{}, err
	}
	if err := s.attachReviewers(ctx, p.ID, rounds); err != nil {
		return Review{}, err
	}
	open := p.DeletedAt == nil
	r := Review{Status: ReviewDraft, Rounds: rounds, CanRequest: open && p.MyRole >= RoleEdit}
	if len(rounds) > 0 {
		r.Status = rounds[0].Status
		r.CanDecide = open && slices.ContainsFunc(rounds[0].Reviewers, func(v Reviewer) bool { return v.ID == u.ID })
	}
	return r, nil
}

func (s *Service) reviewRounds(ctx context.Context, id string) ([]ReviewRound, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.round, u.email, u.name, r.note, r.status, r.created_at
		FROM review_rounds r JOIN users u ON u.id = r.requested_by WHERE r.page_id = ? ORDER BY r.round DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReviewRound
	for rows.Next() {
		var r ReviewRound
		var created int64
		if err := rows.Scan(&r.Round, &r.RequesterEmail, &r.RequesterName, &r.Note, &r.Status, &created); err != nil {
			return nil, err
		}
		r.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) attachReviewers(ctx context.Context, id string, rounds []ReviewRound) error {
	if len(rounds) == 0 {
		return nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT v.round, u.id, u.email, u.name, v.decision, v.note, v.decided_at
		FROM review_reviewers v JOIN users u ON u.id = v.reviewer_id WHERE v.page_id = ? ORDER BY v.rowid`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var round int
		var r Reviewer
		var decided sql.NullInt64
		if err := rows.Scan(&round, &r.ID, &r.Email, &r.Name, &r.Decision, &r.Note, &decided); err != nil {
			return err
		}
		if decided.Valid {
			t := time.Unix(decided.Int64, 0).UTC()
			r.DecidedAt = &t
		}
		if i := slices.IndexFunc(rounds, func(x ReviewRound) bool { return x.Round == round }); i >= 0 {
			rounds[i].Reviewers = append(rounds[i].Reviewers, r)
		}
	}
	return rows.Err()
}
