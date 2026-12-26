package livedata

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"teampages/internal/auth"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

func (s *Service) AddSource(ctx context.Context, u auth.User, pageID string, in SourceInput) (Source, error) {
	if err := s.ownedPage(ctx, u, pageID); err != nil {
		return Source{}, err
	}
	if err := validName(in.Name); err != nil {
		return Source{}, err
	}
	token, err := s.ownerToken(ctx, u)
	if err != nil {
		return Source{}, err
	}
	src, err := s.resolve(ctx, token, in)
	if err != nil {
		return Source{}, err
	}
	if err := s.addInTx(ctx, u.ID, pageID, src); err != nil {
		return Source{}, err
	}
	s.cache.clear()
	return src, nil
}

// addInTx checks the cap and inserts in one transaction; the primary key rejects a duplicate name.
func (s *Service) addInTx(ctx context.Context, ownerID int64, pageID string, src Source) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := stillOwned(ctx, tx, ownerID, pageID); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM page_data_sources WHERE page_id = ?`, pageID).Scan(&count); err != nil {
		return err
	}
	if count >= maxSources {
		return fmt.Errorf("%w: a page can have at most %d data sources", pages.ErrInvalid, maxSources)
	}
	err = s.insertSource(ctx, tx, pageID, src)
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		return fmt.Errorf("%w: a source named %q already exists", pages.ErrInvalid, src.Name)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Service) RemoveSource(ctx context.Context, u auth.User, pageID, name string) error {
	if err := s.ownedPage(ctx, u, pageID); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM page_data_sources WHERE page_id = ?1 AND name = ?2
		AND EXISTS (SELECT 1 FROM pages WHERE id = ?1 AND owner_id = ?3 AND locked_at IS NULL)`, pageID, name, u.ID)
	if err != nil {
		return err
	}
	s.cache.clear()
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, pages.CheckUnlocked(ctx, s.db, pageID), pages.ErrNotFound)
	}
	return nil
}

// SetSources resolves every input before replacing the page's whole list in one transaction.
func (s *Service) SetSources(ctx context.Context, u auth.User, pageID string, in []SourceInput) ([]Source, error) {
	if err := s.ownedPage(ctx, u, pageID); err != nil {
		return nil, err
	}
	if len(in) > maxSources {
		return nil, fmt.Errorf("%w: a page can have at most %d data sources", pages.ErrInvalid, maxSources)
	}
	seen := map[string]bool{}
	for _, x := range in {
		if err := validName(x.Name); err != nil {
			return nil, err
		}
		if seen[x.Name] {
			return nil, fmt.Errorf("%w: source name %q is used twice", pages.ErrInvalid, x.Name)
		}
		seen[x.Name] = true
	}
	out := []Source{}
	if len(in) > 0 {
		token, err := s.ownerToken(ctx, u)
		if err != nil {
			return nil, err
		}
		for _, x := range in {
			src, err := s.resolve(ctx, token, x)
			if err != nil {
				return nil, err
			}
			out = append(out, src)
		}
	}
	if err := s.replaceSources(ctx, u.ID, pageID, out); err != nil {
		return nil, err
	}
	s.cache.clear()
	return out, nil
}

func (s *Service) replaceSources(ctx context.Context, ownerID int64, pageID string, srcs []Source) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := stillOwned(ctx, tx, ownerID, pageID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_data_sources WHERE page_id = ?`, pageID); err != nil {
		return err
	}
	for _, src := range srcs {
		if err := s.insertSource(ctx, tx, pageID, src); err != nil {
			return err
		}
	}
	return tx.Commit()
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Service) insertSource(ctx context.Context, ex execer, pageID string, src Source) error {
	props, err := json.Marshal(src.Properties)
	if err != nil {
		return err
	}
	_, err = ex.ExecContext(ctx, `INSERT INTO page_data_sources(page_id, name, data_source_id, title, properties, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`, pageID, src.Name, src.DataSourceID, src.Title, string(props), s.now().Unix())
	return err
}

// stillOwned refuses a locked page, and stops a source resolved with a token of someone who gave the page away meanwhile.
func stillOwned(ctx context.Context, tx *sql.Tx, ownerID int64, pageID string) error {
	var ok bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pages WHERE id = ? AND owner_id = ? AND deleted_at IS NULL)`, pageID, ownerID).Scan(&ok)
	if err == nil && !ok {
		return pages.ErrForbidden
	}
	return cmp.Or(err, pages.CheckUnlocked(ctx, tx, pageID))
}

// ownedPage allows only the owner of a page that is not in the trash.
func (s *Service) ownedPage(ctx context.Context, u auth.User, pageID string) error {
	p, err := s.pages.Get(ctx, u, pageID)
	switch {
	case err != nil:
		return err
	case p.DeletedAt != nil:
		return pages.ErrNotFound
	case p.MyRole != pages.RoleOwner:
		return pages.ErrForbidden
	}
	return nil
}

// ownerToken treats an unreadable token like a missing one: the owner has to reconnect.
func (s *Service) ownerToken(ctx context.Context, u auth.User) (string, error) {
	token, err := s.token(ctx, u.ID)
	if errors.Is(err, notion.ErrUnreadable) {
		return "", ErrNotConnected
	}
	return token, err
}

func validName(name string) error {
	if !nameRe.MatchString(name) {
		return fmt.Errorf("%w: source name %q must be 1-40 lowercase letters, digits, - or _, starting with a letter or digit",
			pages.ErrInvalid, name)
	}
	return nil
}

// resolve turns a Notion link or id into a stored source and proves the token can read it.
func (s *Service) resolve(ctx context.Context, token string, in SourceInput) (Source, error) {
	if _, err := notion.ParseRef(in.Notion); err != nil {
		return Source{}, fmt.Errorf("%w: source %q: not a Notion database link or id", pages.ErrInvalid, in.Name)
	}
	props := []string{}
	for _, p := range in.Properties {
		if p = strings.TrimSpace(p); p != "" {
			props = append(props, p)
		}
	}
	rctx, cancel := context.WithTimeout(ctx, s.timeout)
	id, title, err := s.nc.Resolve(rctx, token, in.Notion)
	cancel()
	if err == nil && !dsIDRe.MatchString(id) {
		err = errors.New("unexpected data source id")
	}
	if err == nil {
		err = s.check(ctx, token, id, props)
	}
	if err != nil {
		return Source{}, fmt.Errorf("%w: source %q: %s", pages.ErrInvalid, in.Name, notionProblem(err))
	}
	return Source{Name: in.Name, DataSourceID: id, Title: title, Properties: props}, nil
}

// notionProblem describes a Notion failure without Notion's message, which may echo request data.
func notionProblem(err error) string {
	var apiErr *notion.APIError
	switch {
	case errors.Is(err, notion.ErrAmbiguous):
		return err.Error()
	case errors.Is(err, context.DeadlineExceeded):
		return "Notion timed out"
	case errors.As(err, &apiErr):
		return "Notion could not read it (" + apiErr.Error() + "); share the database with your integration"
	}
	return "Notion request failed"
}
