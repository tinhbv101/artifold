package pages

import (
	"context"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"teampages/internal/auth"
)

const (
	maxRefScanBytes = 4 << 20
	maxRefs         = 500
	maxBacklinks    = 50
)

var refRe = regexp.MustCompile(`/a/([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})\b`)

var pageIDRe = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// ValidPageID reports whether s has the shape of a page id.
func ValidPageID(s string) bool { return pageIDRe.MatchString(s) }

// RefIDs returns the sorted, distinct page ids linked as /a/<id> anywhere in texts.
func RefIDs(texts ...string) []string {
	var out []string
	for _, t := range texts {
		for _, m := range refRe.FindAllStringSubmatch(t, -1) {
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// SetRefs replaces the pages that from links to; links to itself are dropped.
func (s *Service) SetRefs(ctx context.Context, from string, to []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_refs WHERE from_page = ?`, from); err != nil {
		return err
	}
	n := 0
	for _, id := range to {
		if id == from || !ValidPageID(id) || n >= maxRefs {
			continue
		}
		n++
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO page_refs(from_page, to_page) SELECT id, ? FROM pages WHERE id = ?`, id, from); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Backlinks lists the untrashed pages that link to id and that u can view, most recently updated first.
func (s *Service) Backlinks(ctx context.Context, u auth.User, id string) ([]Page, error) {
	rows, err := s.db.QueryContext(ctx, pageSelect+`WHERE p.id IN (SELECT from_page FROM page_refs WHERE to_page = ?)
		AND p.id <> ? AND p.deleted_at IS NULL ORDER BY p.updated_at DESC, p.id`, u.ID, u.ID, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Page
	for rows.Next() {
		p, err := scanPage(rows, u)
		if err != nil {
			return nil, err
		}
		if p.MyRole >= RoleView && len(out) < maxBacklinks {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// PublicEmbedTitles maps the pages from links to that anyone may open by public link (on, unexpired, no password), and that from's owner can view, to their titles.
func (s *Service) PublicEmbedTitles(ctx context.Context, from string) (map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.title FROM page_refs r JOIN pages p ON p.id = r.to_page
		JOIN page_links l ON l.page_id = p.id
		JOIN pages src ON src.id = r.from_page
		WHERE r.from_page = ? AND p.deleted_at IS NULL AND l.password_hash IS NULL AND (l.expires_at IS NULL OR l.expires_at > ?)
		AND EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = p.id AND a.user_id = src.owner_id)`,
		from, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, err
		}
		out[id] = title
	}
	return out, rows.Err()
}

func versionRefs(dir string) ([]string, error) {
	var texts []string
	left := maxRefScanBytes
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || left <= 0 {
			return err
		}
		if !slices.Contains([]string{".html", ".htm", ".md", ".txt"}, strings.ToLower(path.Ext(p))) {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, int64(left)))
		if err != nil {
			return err
		}
		left -= len(b)
		texts = append(texts, string(b))
		return nil
	})
	return RefIDs(texts...), err
}
