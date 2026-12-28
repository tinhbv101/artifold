package pages

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
)

const (
	copiesPerMinute = 5
	copyWait        = 15 * time.Second
)

// ErrCopyBusy tells that other copies were being made for too long.
var ErrCopyBusy = errors.New("đang có nhiều bản sao được tạo, hãy thử lại sau ít phút")

// CopyInput says how a page is copied. KeepMine keeps the tasks and rows given to the person who copies; everyone else is taken off.
// Once, when set, is a random word of the dialog: sent again by the same person with the same choices, it answers with the page already made.
type CopyInput struct {
	Title    string
	KeepMine bool
	Once     string
}

func (in CopyInput) pageID(u auth.User, src string) (string, error) {
	if in.Once == "" {
		return newID()
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%d %q %q %q %t", u.ID, src, in.Once, in.Title, in.KeepMine))
	return formatID(sum[:16]), nil
}

// LiveCopier is the live store's part of a copy; *live.Server satisfies it.
type LiveCopier interface {
	// CopyPage reads what u may take along of the live page src. It names the seed file, which the copy goes without, and
	// returns fill, which stores the records in the page id within the transaction that makes it.
	CopyPage(ctx context.Context, u auth.User, src Page, id string, keepMine bool) (seedFile string, fill func(context.Context, *sql.Tx) error, err error)
}

// LiveStore is what the service asks of the live store; *live.Server satisfies it.
type LiveStore interface {
	LiveHandover
	LiveCopier
}

type copyingKey struct{}

// Copying tells whether ctx belongs to the making of a copy, which sets off no webhook or automation.
func Copying(ctx context.Context) bool { return ctx.Value(copyingKey{}) != nil }

// CopyTitle is the name a copy of title is offered in lang, cut to the length a title may have.
func CopyTitle(lang, title string) string {
	name := []rune(i18n.T(lang, "copy.title_0", title))
	return string(name[:min(len(name), maxTitleRunes)])
}

// Copy makes a new private page of u from what u can see of the page now: the files of its current version and, for a live
// page, the records its kind lets a copy take. The copy stays in the page's workspace when u is a member of it. Copies are
// made one at a time, because a large one holds the only database connection while its records are stored.
func (s *Service) Copy(ctx context.Context, u auth.User, id string, in CopyInput) (Page, error) {
	if u.External {
		return Page{}, ErrForbidden
	}
	title, err := validTitle(in.Title)
	if err != nil {
		return Page{}, err
	}
	if !s.copyTurns.Allow(fmt.Sprint(u.ID)) {
		return Page{}, ErrTooFast
	}
	free, err := s.copyTurn(ctx)
	if err != nil {
		return Page{}, err
	}
	defer free()
	newID, err := in.pageID(u, id)
	if err != nil {
		return Page{}, err
	}
	var trashed bool
	switch err := s.db.QueryRowContext(ctx, `SELECT deleted_at IS NOT NULL FROM pages WHERE id = ?`, newID).Scan(&trashed); {
	case err == nil && !trashed:
		return s.Get(ctx, u, newID)
	case err == nil:
		if newID, err = (CopyInput{}).pageID(u, id); err != nil {
			return Page{}, err
		}
	case !errors.Is(err, sql.ErrNoRows):
		return Page{}, err
	}
	src, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return Page{}, err
	}
	if src.DeletedAt != nil {
		return Page{}, ErrNotFound
	}
	seed, fill := "", func(context.Context, *sql.Tx) error { return nil }
	if src.LiveKind != "" {
		if seed, fill, err = s.live.CopyPage(ctx, u, src, newID, in.KeepMine); err != nil {
			return Page{}, err
		}
	}
	files, err := readTree(s.versionDir(id, src.CurrentVersion))
	if errors.Is(err, fs.ErrNotExist) {
		return Page{}, ErrNotFound
	}
	if err != nil {
		return Page{}, err
	}
	files = slices.DeleteFunc(s.readable(src, files), func(f File) bool { return seed != "" && f.Path == seed })
	if err := s.storeVersion(ctx, newID, 1, files, func(tx *sql.Tx) error {
		ws, err := copyPlace(ctx, tx, u, src)
		if err != nil {
			return err
		}
		if err := s.insertPage(ctx, tx, newPage{newID, title, src.LiveKind, u.ID, ws}, files); err != nil {
			return err
		}
		if err := fill(ctx, tx); err != nil {
			return err
		}
		return checkQuotaIn(ctx, tx, u.ID, 0)
	}); err != nil {
		return Page{}, err
	}
	s.versionAdded(context.WithValue(context.WithoutCancel(ctx), copyingKey{}, true), newID, 1, u.ID, src.LiveKind)
	s.indexChanged(newID)
	s.audit(ctx, u.ID, "copy", newID, map[string]any{"title": title, "from": id})
	return s.Get(ctx, u, newID)
}

func (s *Service) copyTurn(ctx context.Context) (free func(), err error) {
	wait := time.NewTimer(s.copyWait)
	defer wait.Stop()
	select {
	case s.copySlot <- struct{}{}:
		return func() { <-s.copySlot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-wait.C:
		return nil, ErrCopyBusy
	}
}

// copyPlace checks, in the transaction that makes the copy, that u can still open src and that the version read is still
// there, and returns the workspace the copy belongs to.
func copyPlace(ctx context.Context, tx *sql.Tx, u auth.User, src Page) (sql.NullInt64, error) {
	now, err := scanPage(tx.QueryRowContext(ctx, onePageSelect, u.ID, src.ID, u.ID, src.ID), u)
	if errors.Is(err, sql.ErrNoRows) || err == nil && (now.MyRole == RoleNone || now.DeletedAt != nil) {
		return sql.NullInt64{}, ErrNotFound
	}
	if err != nil {
		return sql.NullInt64{}, err
	}
	var kept, member bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page_versions WHERE page_id = ? AND version = ?),
		EXISTS (SELECT 1 FROM workspace_users WHERE workspace_id = ? AND user_id = ?)`,
		src.ID, src.CurrentVersion, now.WorkspaceID, u.ID).Scan(&kept, &member); err != nil {
		return sql.NullInt64{}, err
	}
	if !kept {
		return sql.NullInt64{}, ErrNotFound
	}
	return sql.NullInt64{Int64: now.WorkspaceID, Valid: member}, nil
}

type newPage struct {
	id, title, kind string
	owner           int64
	workspace       sql.NullInt64
}

func (s *Service) insertPage(ctx context.Context, tx *sql.Tx, p newPage, files []File) error {
	now := s.now().Unix()
	if _, err := tx.ExecContext(ctx, `INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind, workspace_id)
		VALUES (?, ?, ?, 1, ?, ?, ?, ?)`, p.id, p.owner, p.title, now, now, p.kind, p.workspace); err != nil {
		return err
	}
	if err := bindKind(ctx, tx, p.id, p.kind, true); err != nil {
		return err
	}
	return insertVersion(ctx, tx, p.id, 1, p.owner, now, files)
}
