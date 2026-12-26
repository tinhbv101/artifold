// Package glossary keeps the terms a team or a workspace explains to its members.
package glossary

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

const (
	MaxTerms     = 1000
	MaxTerm      = 80
	MaxSpellings = 10
	MaxMeaning   = 500
)

// Term is one entry as a given reader may see it: the page fields are empty when that reader cannot open the page.
type Term struct {
	ID            int64     `json:"id"`
	Term          string    `json:"term"`
	Spellings     []string  `json:"spellings"`
	Meaning       string    `json:"meaning"`
	WorkspaceID   int64     `json:"workspace_id,omitempty"`
	WorkspaceName string    `json:"workspace,omitempty"`
	PageID        string    `json:"page_id,omitempty"`
	PageTitle     string    `json:"page_title,omitempty"`
	Author        string    `json:"author,omitempty"`
	CanEdit       bool      `json:"can_edit"`
	UpdatedAt     time.Time `json:"updated_at"`
	Version       int64     `json:"-"`
	authorID      int64
}

// Input is a new term; Workspace 0 is the whole team.
type Input struct {
	Term      string
	Spellings []string
	Meaning   string
	Workspace int64
	Page      string
}

// Patch changes the fields that are set. With Version it changes nothing once the term has another version.
type Patch struct {
	Term      *string   `json:"term"`
	Spellings *[]string `json:"spellings"`
	Meaning   *string   `json:"meaning"`
	Workspace *int64    `json:"workspace_id"`
	Page      *string   `json:"page_id"`
	Version   *int64    `json:"-"`
}

// ErrStale refuses a change made from an older version of the term.
var ErrStale = errors.New("the term has changed since it was read")

// DuplicateError names the term that already has this spelling in the same place.
type DuplicateError struct {
	ID         int64
	Term, Same string
}

func (e *DuplicateError) message() error {
	return i18n.Wrap(pages.ErrInvalid, "“{0}” đã có trong từ điển, ở thuật ngữ “{1}” (số {2})", e.Same, e.Term, e.ID)
}

func (e *DuplicateError) Error() string { return e.message().Error() }

func (e *DuplicateError) Unwrap() error { return e.message() }

// Audit records who changed the glossary.
type Audit func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)

type Service struct {
	db    *sql.DB
	pages *pages.Service
	now   func() time.Time
	audit Audit
}

func New(db *sql.DB, ps *pages.Service, now func() time.Time, audit Audit) *Service {
	return &Service{db, ps, now, audit}
}

const selectTerms = `SELECT g.id, g.term, g.spellings, g.meaning, COALESCE(g.workspace_id, 0), COALESCE(w.name, ''), COALESCE(g.page_id, ''),
	COALESCE(g.author_id, 0), COALESCE(NULLIF(u.name, ''), u.email, ''), g.updated_at, g.version
	FROM glossary_terms g LEFT JOIN workspaces w ON w.id = g.workspace_id LEFT JOIN users u ON u.id = g.author_id
	WHERE (g.workspace_id IS NULL OR EXISTS (SELECT 1 FROM workspace_users m WHERE m.workspace_id = g.workspace_id AND m.user_id = ?))`

func (s *Service) load(ctx context.Context, u auth.User, where string, args ...any) ([]Term, error) {
	if u.External {
		return nil, pages.ErrNotFound
	}
	out, linked, err := readTerms(ctx, s.db, u, where, args)
	if err != nil {
		return nil, err
	}
	titles, err := s.pages.VisibleTitles(ctx, u, linked)
	if err != nil {
		return nil, err
	}
	for i := range out {
		title, open := titles[out[i].PageID]
		if out[i].PageTitle = title; !open {
			out[i].PageID = ""
		}
	}
	return out, nil
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func readTerms(ctx context.Context, q querier, u auth.User, where string, args []any) (out []Term, linked []string, err error) {
	rows, err := q.QueryContext(ctx, selectTerms+where, append([]any{u.ID}, args...)...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out, linked = []Term{}, []string{}
	for rows.Next() {
		var t Term
		var spellings string
		var at int64
		if err := rows.Scan(&t.ID, &t.Term, &spellings, &t.Meaning, &t.WorkspaceID, &t.WorkspaceName, &t.PageID, &t.authorID, &t.Author, &at, &t.Version); err != nil {
			return nil, nil, err
		}
		if err := json.Unmarshal([]byte(spellings), &t.Spellings); err != nil {
			return nil, nil, err
		}
		t.UpdatedAt, t.CanEdit = time.Unix(at, 0).UTC(), u.IsAdmin || t.authorID == u.ID
		if t.PageID != "" {
			linked = append(linked, t.PageID)
		}
		out = append(out, t)
	}
	return out, linked, rows.Err()
}

// List returns every term u may read, in alphabetical order.
func (s *Service) List(ctx context.Context, u auth.User) ([]Term, error) {
	out, err := s.load(ctx, u, "")
	slices.SortFunc(out, func(a, b Term) int {
		if c := strings.Compare(pages.FoldVietnamese(a.Term), pages.FoldVietnamese(b.Term)); c != 0 {
			return c
		}
		return int(a.ID - b.ID)
	})
	return out, err
}

// Search keeps the terms holding every word of q in the term, its spellings or its explanation, whatever the accents.
func Search(list []Term, q string) []Term {
	words := strings.Fields(pages.FoldVietnamese(compose(q)))
	out := []Term{}
	for _, t := range list {
		text := pages.FoldVietnamese(strings.Join(append([]string{t.Term, t.Meaning}, t.Spellings...), "\n"))
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) }) {
			out = append(out, t)
		}
	}
	return out
}

func (s *Service) Get(ctx context.Context, u auth.User, id int64) (Term, error) {
	list, err := s.load(ctx, u, " AND g.id = ?", id)
	if err != nil {
		return Term{}, err
	}
	if len(list) == 0 {
		return Term{}, pages.ErrNotFound
	}
	return list[0], nil
}

// ForPage returns the terms to explain on a page u can open: those of the page's workspace if u belongs to it, then the
// team's. A team term the workspace has too is left out.
func (s *Service) ForPage(ctx context.Context, u auth.User, pageID string) ([]Term, error) {
	p, err := s.pages.Get(ctx, u, pageID)
	if err != nil {
		return nil, err
	}
	list, err := s.load(ctx, u, " AND (g.workspace_id IS NULL OR g.workspace_id = ?) ORDER BY g.workspace_id IS NULL, g.id", p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	own := map[string]bool{}
	return slices.DeleteFunc(list, func(t Term) bool {
		if t.WorkspaceID == 0 {
			return own[key(t.Term)]
		}
		for _, w := range append(t.Spellings, t.Term) {
			own[key(w)] = true
		}
		return false
	}), nil
}

func (s *Service) Add(ctx context.Context, u auth.User, in Input) (Term, error) {
	if u.External {
		return Term{}, pages.ErrNotFound
	}
	if err := s.canOpen(ctx, u, in.Page); err != nil {
		return Term{}, err
	}
	t := Term{Term: in.Term, Spellings: in.Spellings, Meaning: in.Meaning, WorkspaceID: in.Workspace, PageID: in.Page, authorID: u.ID}
	return s.change(ctx, u, "glossary_add", func(tx *sql.Tx) (Term, error) {
		return write(ctx, tx, u, t, t.WorkspaceID != 0, s.now())
	})
}

func (s *Service) Update(ctx context.Context, u auth.User, id int64, in Patch) (Term, error) {
	seen, err := s.Get(ctx, u, id)
	if err != nil {
		return Term{}, err
	}
	if in.Page != nil && seen.CanEdit {
		if err := s.canOpen(ctx, u, *in.Page); err != nil {
			return Term{}, err
		}
	}
	return s.change(ctx, u, "glossary_edit", func(tx *sql.Tx) (Term, error) {
		t, err := own(ctx, tx, u, id)
		if err != nil {
			return Term{}, err
		}
		if in.Version != nil && *in.Version != t.Version {
			return Term{}, ErrStale
		}
		if in.Page != nil && *in.Page == "" && t.PageID != seen.PageID {
			return Term{}, i18n.Wrap(pages.ErrInvalid, "thuật ngữ này dẫn tới một trang bạn không mở được, nên liên kết được giữ lại")
		}
		moved := in.Workspace != nil && *in.Workspace != 0 && *in.Workspace != t.WorkspaceID
		set(&t.Term, in.Term)
		set(&t.Spellings, in.Spellings)
		set(&t.Meaning, in.Meaning)
		set(&t.WorkspaceID, in.Workspace)
		set(&t.PageID, in.Page)
		return write(ctx, tx, u, t, moved, s.now())
	})
}

func set[T any](to, from *T) {
	if from != nil {
		*to = *from
	}
}

func (s *Service) Delete(ctx context.Context, u auth.User, id int64) error {
	if u.External {
		return pages.ErrNotFound
	}
	t, err := s.inTx(ctx, func(tx *sql.Tx) (Term, error) {
		t, err := own(ctx, tx, u, id)
		if err == nil {
			_, err = tx.ExecContext(ctx, `DELETE FROM glossary_terms WHERE id = ?`, id)
		}
		return t, err
	})
	if err != nil {
		return err
	}
	s.record(ctx, u, "glossary_delete", t)
	return nil
}

func own(ctx context.Context, tx *sql.Tx, u auth.User, id int64) (Term, error) {
	list, _, err := readTerms(ctx, tx, u, " AND g.id = ?", []any{id})
	switch {
	case err != nil:
		return Term{}, err
	case len(list) == 0:
		return Term{}, pages.ErrNotFound
	case !list[0].CanEdit:
		return Term{}, pages.ErrForbidden
	}
	return list[0], nil
}

func (s *Service) canOpen(ctx context.Context, u auth.User, pageID string) error {
	if pageID == "" {
		return nil
	}
	titles, err := s.pages.VisibleTitles(ctx, u, []string{pageID})
	if err != nil {
		return err
	}
	if _, open := titles[pageID]; !open {
		return i18n.Wrap(pages.ErrInvalid, "không có trang này, hoặc bạn không mở được nó")
	}
	return nil
}

func (s *Service) record(ctx context.Context, u auth.User, action string, t Term) {
	details := map[string]any{"id": t.ID}
	if t.WorkspaceID != 0 {
		details["workspace"] = t.WorkspaceID
	} else {
		details["name"] = t.Term
	}
	s.audit(ctx, u.ID, action, "", details)
}

func (s *Service) inTx(ctx context.Context, do func(*sql.Tx) (Term, error)) (Term, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Term{}, err
	}
	defer tx.Rollback()
	t, err := do(tx)
	if err != nil {
		return Term{}, err
	}
	return t, tx.Commit()
}

func (s *Service) change(ctx context.Context, u auth.User, action string, do func(*sql.Tx) (Term, error)) (Term, error) {
	t, err := s.inTx(ctx, do)
	if err != nil {
		return Term{}, err
	}
	s.record(ctx, u, action, t)
	return s.Get(ctx, u, t.ID)
}

func write(ctx context.Context, tx *sql.Tx, u auth.User, t Term, moved bool, now time.Time) (Term, error) {
	var err error
	if t.Term, err = cleanTerm(t.Term); err != nil {
		return Term{}, err
	}
	if t.Spellings, err = cleanSpellings(t.Term, t.Spellings); err != nil {
		return Term{}, err
	}
	if t.Meaning, err = cleanMeaning(t.Meaning); err != nil {
		return Term{}, err
	}
	if moved {
		var member bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workspace_users WHERE workspace_id = ? AND user_id = ?)`, t.WorkspaceID, u.ID).Scan(&member); err != nil {
			return Term{}, err
		}
		if !member {
			return Term{}, pages.ErrNotFound
		}
	}
	if err := free(ctx, tx, t); err != nil {
		return Term{}, err
	}
	spellings, err := json.Marshal(t.Spellings)
	if err != nil {
		return Term{}, err
	}
	ws, page := sql.NullInt64{Int64: t.WorkspaceID, Valid: t.WorkspaceID != 0}, sql.NullString{String: t.PageID, Valid: t.PageID != ""}
	if t.ID == 0 {
		err = tx.QueryRowContext(ctx, `INSERT INTO glossary_terms(workspace_id, term, spellings, meaning, page_id, author_id, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?) RETURNING id`, ws, t.Term, string(spellings), t.Meaning, page, t.authorID, now.Unix()).Scan(&t.ID)
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE glossary_terms SET workspace_id = ?, term = ?, spellings = ?, meaning = ?, page_id = ?, updated_at = ?, version = version + 1
			WHERE id = ?`, ws, t.Term, string(spellings), t.Meaning, page, now.Unix(), t.ID)
	}
	return t, err
}

func free(ctx context.Context, tx *sql.Tx, t Term) error {
	rows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(workspace_id, 0), term, spellings FROM glossary_terms WHERE id <> ?`, t.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	words, n := map[string]string{}, 0
	for _, w := range append([]string{t.Term}, t.Spellings...) {
		words[key(w)] = w
	}
	for rows.Next() {
		var id, ws int64
		var term, raw string
		if err := rows.Scan(&id, &ws, &term, &raw); err != nil {
			return err
		}
		if n++; ws != t.WorkspaceID {
			continue
		}
		var spellings []string
		if err := json.Unmarshal([]byte(raw), &spellings); err != nil {
			return err
		}
		for _, w := range append(spellings, term) {
			if same, taken := words[key(w)]; taken {
				return &DuplicateError{ID: id, Term: term, Same: same}
			}
		}
	}
	if t.ID == 0 && n >= MaxTerms {
		return i18n.Wrap(pages.ErrInvalid, "từ điển đã đủ {0} thuật ngữ, tính cả thuật ngữ của mọi không gian; hãy xoá bớt", MaxTerms)
	}
	return rows.Err()
}

// Shown reports whether u wants terms underlined in documents.
func (s *Service) Shown(ctx context.Context, u auth.User) (bool, error) {
	var off bool
	err := s.db.QueryRowContext(ctx, `SELECT glossary_off FROM users WHERE id = ?`, u.ID).Scan(&off)
	return !off, err
}

func (s *Service) SetShown(ctx context.Context, u auth.User, on bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE users SET glossary_off = ? WHERE id = ?`, !on, u.ID)
	return err
}

// Place is a workspace the caller belongs to.
type Place struct {
	ID   int64
	Name string
}

// Places lists the workspaces whose terms u may read and add to.
func (s *Service) Places(ctx context.Context, u auth.User) ([]Place, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT w.id, w.name FROM workspaces w WHERE w.id IN (SELECT workspace_id FROM workspace_users WHERE user_id = ?) ORDER BY w.name`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Place
	for rows.Next() {
		var p Place
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// CountByWorkspace tells an administrator how many terms go with each workspace, whether or not they belong to it.
func (s *Service) CountByWorkspace(ctx context.Context, u auth.User) (map[int64]int, error) {
	if !u.IsAdmin {
		return nil, pages.ErrForbidden
	}
	rows, err := s.db.QueryContext(ctx, `SELECT workspace_id, count(*) FROM glossary_terms WHERE workspace_id IS NOT NULL GROUP BY workspace_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}
