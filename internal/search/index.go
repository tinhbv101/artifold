package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxBody caps the indexed text of one page, in bytes.
const MaxBody = 200 << 10

const snippetRunes = 160

// maxTerms bounds query cost, which grows quadratically with the term count.
const maxTerms = 16

const defaultLimit = 50

// Index reads and writes the page_search FTS5 table.
type Index struct{ db *sql.DB }

func New(db *sql.DB) *Index { return &Index{db: db} }

// Hit is one matching page; Snippet marks matches with \x02…\x03 and is empty when only the title matched.
type Hit struct {
	PageID     string
	TitleMatch bool
	Snippet    string
	Rank       float64
}

// Put replaces the page's row.
func (ix *Index) Put(ctx context.Context, pageID, title, body string) error {
	body = clean(body)
	if len(body) > MaxBody {
		i := MaxBody
		for i > 0 && !utf8.RuneStart(body[i]) {
			i--
		}
		body = body[:i]
	}
	tx, err := ix.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_search WHERE page_id = ?`, pageID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO page_search(page_id, title, body) VALUES (?, ?, ?)`, pageID, clean(title), body); err != nil {
		return err
	}
	return tx.Commit()
}

// SetTitle updates the title of an indexed page; a page without a row is left for Put.
func (ix *Index) SetTitle(ctx context.Context, pageID, title string) error {
	_, err := ix.db.ExecContext(ctx, `UPDATE page_search SET title = ? WHERE page_id = ?`, clean(title), pageID)
	return err
}

func (ix *Index) Delete(ctx context.Context, pageID string) error {
	_, err := ix.db.ExecContext(ctx, `DELETE FROM page_search WHERE page_id = ?`, pageID)
	return err
}

func (ix *Index) Has(ctx context.Context, pageID string) (bool, error) {
	var ok bool
	err := ix.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM page_search WHERE page_id = ?)`, pageID).Scan(&ok)
	return ok, err
}

// Search returns up to limit pages (defaultLimit when limit <= 0) matching every term, title matches first, then by bm25.
func (ix *Index) Search(ctx context.Context, query string, limit int) ([]Hit, error) {
	return ix.search(ctx, query, "", limit)
}

// SearchIn is Search over only the given page IDs, so the limit applies after an access filter.
func (ix *Index) SearchIn(ctx context.Context, query string, pageIDs []string, limit int) ([]Hit, error) {
	if len(pageIDs) == 0 {
		return nil, nil
	}
	b, err := json.Marshal(pageIDs)
	if err != nil {
		return nil, err
	}
	return ix.search(ctx, query, ` AND page_id IN (SELECT value FROM json_each(?3))`, limit, string(b))
}

// search runs a whole-word pass, then a prefix pass that fills the rest, so short words cannot bury exact hits.
func (ix *Index) search(ctx context.Context, query, and string, limit int, extra ...any) ([]Hit, error) {
	terms := matchTerms(query)
	if len(terms) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	hits, err := ix.run(ctx, strings.Join(terms, " AND "), and, limit, extra)
	if err != nil || len(hits) == limit {
		return hits, err
	}
	more, err := ix.run(ctx, MatchQuery(query), and, limit, extra)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(hits))
	for _, h := range hits {
		seen[h.PageID] = true
	}
	for _, h := range more {
		if len(hits) == limit {
			break
		}
		if !seen[h.PageID] {
			hits = append(hits, h)
		}
	}
	return hits, nil
}

func (ix *Index) run(ctx context.Context, expr, and string, limit int, extra []any) ([]Hit, error) {
	rows, err := ix.db.QueryContext(ctx, `
		SELECT page_id,
		       rowid IN (SELECT rowid FROM page_search WHERE title MATCH ?1) AS tm,
		       snippet(page_search, 2, char(2), char(3), '…', 16),
		       bm25(page_search, 0, 10, 1) AS r
		FROM page_search WHERE page_search MATCH ?1`+and+`
		ORDER BY tm DESC, r LIMIT ?2`, append([]any{expr, limit}, extra...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []Hit
	for rows.Next() {
		var h Hit
		if err := rows.Scan(&h.PageID, &h.TitleMatch, &h.Snippet, &h.Rank); err != nil {
			return nil, err
		}
		h.Snippet = trimSnippet(h.Snippet)
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// MatchQuery turns user text into an FTS5 expression of quoted prefix terms, ANDed, so no FTS syntax passes through.
func MatchQuery(user string) string {
	terms := matchTerms(user)
	for i := range terms {
		terms[i] += "*"
	}
	return strings.Join(terms, " AND ")
}

// matchTerms quotes each usable word of the user's text as an FTS phrase.
func matchTerms(user string) []string {
	var terms []string
	// Control runes become separators; a NUL would end the FTS expression mid-string.
	user = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, user)
	for _, f := range strings.Fields(user) {
		if len(terms) == maxTerms {
			break
		}
		// A term with no letter or digit tokenizes to nothing, and an empty phrase is an FTS error.
		if strings.IndexFunc(f, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) < 0 {
			continue
		}
		terms = append(terms, `"`+strings.ReplaceAll(f, `"`, `""`)+`"`)
	}
	return terms
}

// clean drops the snippet marker characters so indexed text can never fake a match marker.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\x02' || r == '\x03' {
			return ' '
		}
		return r
	}, s)
}

// trimSnippet keeps at most snippetRunes around the first match; long tokens can make FTS5 snippets huge.
func trimSnippet(s string) string {
	start := strings.IndexByte(s, '\x02')
	if start < 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= snippetRunes {
		return s
	}
	first := utf8.RuneCountInString(s[:start])
	from := max(0, min(first-snippetRunes/3, len(r)-snippetRunes))
	out := string(r[from : from+snippetRunes])
	if strings.Count(out, "\x02") > strings.Count(out, "\x03") {
		out += "\x03"
	}
	return out
}

// SplitSnippet removes the match markers and returns the first match's [start, end) byte offsets in the plain text, nil when none.
func SplitSnippet(s string) (string, []int) {
	start := strings.IndexByte(s, '\x02')
	end := -1
	if start >= 0 {
		if i := strings.IndexByte(s[start:], '\x03'); i >= 0 {
			end = start + i - 1 // the start marker is gone from the plain text
		}
	}
	plain := strings.NewReplacer("\x02", "", "\x03", "").Replace(s)
	if end < 0 {
		return plain, nil
	}
	return plain, []int{start, end}
}
