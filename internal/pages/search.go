package pages

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"teampages/internal/search"
)

// OnIndex registers fn to run after a committed change to a page's title or files, or its purge.
func (s *Service) OnIndex(fn func(pageID string)) { s.onIndex = fn }

func (s *Service) indexChanged(id string) {
	if s.onIndex != nil {
		s.onIndex(id)
	}
}

// SearchIndex is the page text index List searches.
func (s *Service) SearchIndex() *search.Index { return s.index }

// IndexDoc is what the search index needs from a page; Body is empty for live pages, whose text lives in records.
type IndexDoc struct {
	Title, LiveKind, Body, Comments, Meta string
	Version                               int
	Refs                                  []string
}

// IndexDoc reads a page's title and current text with no user check; trashed pages count, purged ones are ErrNotFound.
func (s *Service) IndexDoc(ctx context.Context, id string) (IndexDoc, error) {
	var d IndexDoc
	err := s.db.QueryRowContext(ctx, `SELECT p.title, p.current_version, p.live_kind,
		trim(u.name || ' ' || COALESCE((SELECT group_concat(tag, ' ') FROM (SELECT tag FROM page_tags WHERE page_id = p.id ORDER BY tag)), ''))
		FROM pages p JOIN users u ON u.id = p.owner_id WHERE p.id = ?`, id).
		Scan(&d.Title, &d.Version, &d.LiveKind, &d.Meta)
	if errors.Is(err, sql.ErrNoRows) {
		return IndexDoc{}, ErrNotFound
	}
	if err != nil {
		return IndexDoc{}, err
	}
	if d.Comments, err = s.commentText(ctx, id); err != nil {
		return d, err
	}
	d.Refs = RefIDs(d.Comments)
	if d.LiveKind != "" {
		return d, nil
	}
	d.Body, err = versionText(s.versionDir(id, d.Version))
	if err == nil {
		var files []string
		files, err = versionRefs(s.versionDir(id, d.Version))
		d.Refs = slices.Compact(slices.Sorted(slices.Values(append(files, d.Refs...))))
	}
	if errors.Is(err, fs.ErrNotExist) {
		return IndexDoc{}, ErrNotFound // purged between the query and the walk
	}
	return d, err
}

func (s *Service) commentText(ctx context.Context, id string) (string, error) {
	var text string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(group_concat(body, ' '), '') FROM (SELECT body FROM page_comments WHERE page_id = ? ORDER BY id)`, id).Scan(&text)
	return text, err
}

// versionText joins the text of a version's HTML, Markdown and text files, index.html first, up to search.MaxBody.
func versionText(dir string) (string, error) {
	var parts []string
	size := 0
	add := func(rel string) error {
		left := search.MaxBody - size - 1
		ext := strings.ToLower(path.Ext(rel))
		if left <= 0 || !slices.Contains([]string{".html", ".htm", ".md", ".txt"}, ext) {
			return nil
		}
		f, err := os.Open(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return err
		}
		defer f.Close()
		var text string
		if ext == ".html" || ext == ".htm" {
			text = search.HTMLText(f, left)
		} else {
			b, err := io.ReadAll(io.LimitReader(f, int64(left)))
			if err != nil {
				return err
			}
			text = strings.TrimSpace(strings.ToValidUTF8(string(b), ""))
		}
		if text != "" {
			parts = append(parts, text)
			size += len(text) + 1
		}
		return nil
	}
	if err := add("index.html"); err != nil {
		return "", err
	}
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || filepath.ToSlash(rel) == "index.html" {
			return err
		}
		return add(filepath.ToSlash(rel))
	})
	return strings.Join(parts, " "), err
}

// DeleteOrphanIndexRows drops index rows whose page is gone, e.g. purged while a queued delete was lost.
func (s *Service) DeleteOrphanIndexRows(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM page_search WHERE page_id NOT IN (SELECT id FROM pages)`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// UnindexedPageIDs lists pages, trashed ones included, that have no search row yet, for the startup backfill.
func (s *Service) UnindexedPageIDs(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM pages WHERE id NOT IN (SELECT page_id FROM page_search) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// match keeps the pages whose title contains q or whose text matches it, title matches first, then by rank.
// Only the given (already access-filtered) pages are searched, so no hit or snippet escapes the tab.
func (s *Service) match(ctx context.Context, ps []Page, q string) ([]Page, error) {
	ids := make([]string, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	hits, err := s.index.SearchIn(ctx, q, ids, 0)
	if err != nil {
		return nil, err
	}
	pos := make(map[string]int, len(hits))
	for i, h := range hits {
		pos[h.PageID] = i
	}
	type ranked struct {
		p     Page
		title bool
		pos   int
	}
	lower := strings.ToLower(q)
	var keep []ranked
	for i, p := range ps {
		at, hit := pos[p.ID]
		// The substring test keeps mid-word title matches and pages the worker has not indexed yet.
		sub := strings.Contains(strings.ToLower(p.Title), lower)
		if !hit && !sub && !metaMatch(p, lower) {
			continue
		}
		r := ranked{p: p, title: sub, pos: len(hits) + i}
		if hit {
			r.title, r.pos = sub || hits[at].TitleMatch, at
			r.p.Snippet, r.p.SnippetMatch = search.SplitSnippet(hits[at].Snippet)
		}
		keep = append(keep, r)
	}
	slices.SortStableFunc(keep, func(a, b ranked) int {
		if a.title != b.title {
			if a.title {
				return -1
			}
			return 1
		}
		return a.pos - b.pos
	})
	out := make([]Page, len(keep))
	for i, r := range keep {
		out[i] = r.p
	}
	return out, nil
}

func metaMatch(p Page, lower string) bool {
	return strings.Contains(strings.ToLower(p.OwnerName), lower) ||
		slices.ContainsFunc(p.Tags, func(t string) bool { return strings.Contains(t, lower) })
}
