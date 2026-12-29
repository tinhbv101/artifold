package pages

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
)

// Version is one published set of files. Kept marks the current one and the one people were last asked to confirm having read, which are
// never deleted.
type Version struct {
	Number      int
	AuthorEmail string
	CreatedAt   time.Time
	SizeBytes   int64
	Kept        bool
}

const keptVersion = `(v.version = (SELECT p.current_version FROM pages p WHERE p.id = v.page_id) OR v.version =
	(SELECT r.version FROM read_rounds r WHERE r.page_id = v.page_id ORDER BY r.round DESC LIMIT 1))`

// ListVersions returns the page's versions, newest first.
func (s *Service) ListVersions(ctx context.Context, u auth.User, id string) ([]Version, error) {
	if _, err := s.authorize(ctx, u, id, RoleView); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT v.version, u.email, v.created_at, v.size_bytes, coalesce(`+keptVersion+`, 0)
		FROM page_versions v JOIN users u ON u.id = v.created_by WHERE v.page_id = ? ORDER BY v.version DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Version
	for rows.Next() {
		var v Version
		var created int64
		if err := rows.Scan(&v.Number, &v.AuthorEmail, &created, &v.SizeBytes, &v.Kept); err != nil {
			return nil, err
		}
		v.CreatedAt = time.Unix(created, 0).UTC()
		out = append(out, v)
	}
	return out, rows.Err()
}

// RestoreVersion publishes a copy of an older version as the new current one.
func (s *Service) RestoreVersion(ctx context.Context, u auth.User, id string, version int) (Page, error) {
	p, err := s.authorize(ctx, u, id, RoleEdit)
	if err != nil {
		return Page{}, err
	}
	if version < 1 || p.DeletedAt != nil {
		return Page{}, ErrNotFound
	}
	if version == p.CurrentVersion {
		return Page{}, fmt.Errorf("%w: v%d is already the current version", ErrInvalid, version)
	}
	files, err := s.ReadFiles(ctx, u, id, version)
	if err != nil {
		return Page{}, err
	}
	return s.NewVersion(ctx, u, id, p.CurrentVersion, files, nil)
}

// DeleteVersion deletes one version of u's page for good.
func (s *Service) DeleteVersion(ctx context.Context, u auth.User, id string, version int) error {
	gone, err := s.deleteVersions(ctx, u, id, version)
	if err != nil || gone > 0 {
		return err
	}
	if _, err := s.VersionAuthor(ctx, id, version); err != nil {
		return err
	}
	return fmt.Errorf("%w: phiên bản này là bản hiện tại hoặc đang dùng để xác nhận đã đọc nên không xoá được", ErrInvalid)
}

// DeleteOldVersions deletes every version of u's page for good, save the kept ones.
func (s *Service) DeleteOldVersions(ctx context.Context, u auth.User, id string) error {
	_, err := s.deleteVersions(ctx, u, id, 0)
	return err
}

func (s *Service) deleteVersions(ctx context.Context, u auth.User, id string, version int) (int, error) {
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return 0, err
	}
	if p.DeletedAt != nil {
		return 0, ErrNotFound
	}
	away, err := writeTree(filepath.Join(s.dataDir, "tmp"), nil)
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(away)
	gone, freed, err := s.dropVersions(ctx, u, id, version)
	if err != nil || len(gone) == 0 {
		return 0, err
	}
	var errs []error
	var names []string
	for _, v := range gone {
		names = append(names, strconv.Itoa(v))
		if err := os.Rename(s.versionDir(id, v), filepath.Join(away, strconv.Itoa(v))); !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	s.audit(ctx, u.ID, "version_delete", id, map[string]any{"version": strings.Join(names, ", "), "bytes": freed})
	return len(gone), errors.Join(append(errs, os.RemoveAll(away))...)
}

func (s *Service) dropVersions(ctx context.Context, u auth.User, id string, version int) (gone []int, freed int64, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	if err := errors.Join(StillOwner(ctx, tx, id, u.ID), CheckUnlocked(ctx, tx, id)); err != nil {
		return nil, 0, err
	}
	rows, err := tx.QueryContext(ctx, `DELETE FROM page_versions AS v WHERE v.page_id = ?1 AND (?2 = 0 OR v.version = ?2) AND NOT coalesce(`+keptVersion+`, 0)
		RETURNING version, size_bytes`, id, version)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var v int
		var size int64
		if err := rows.Scan(&v, &size); err != nil {
			return nil, 0, err
		}
		gone, freed = append(gone, v), freed+size
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, 0, err
	}
	return gone, freed, tx.Commit()
}
