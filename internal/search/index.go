package search

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// MaxBody caps the indexed text of one page, in bytes.
const MaxBody = 200 << 10

const (
	// maxTerms bounds query cost, which grows quadratically with the term count.
	maxTerms      = 16
	maxQueryRunes = 200

	// joiningAccents are the marks that unicode61 keeps inside a token.
	joiningAccents = "\u0300\u0301\u0302\u0303\u0304\u0306\u0307\u0308\u0309\u030a\u030b\u030c\u030f\u0311\u031b\u0323\u0324\u0325\u0326\u0327\u0328\u032d\u032e\u0330\u0331"
)

const defaultLimit = 50

// MaxTime bounds one search, which holds the only database connection.
const MaxTime = 2 * time.Second

// Index reads and writes the page_search FTS5 table.
type Index struct {
	db      *sql.DB
	maxTime time.Duration
}

func New(db *sql.DB) *Index { return &Index{db: db, maxTime: MaxTime} }

// Hit is one matching page; Snippet marks matches with \x02…\x03 and is empty when only the title matched.
type Hit struct {
	PageID     string
	TitleMatch bool
	Snippet    string
	Rank       float64
	row        int64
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
	if len(matchTerms(query)) == 0 {
		return nil, nil
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	ctx, cancel := context.WithTimeout(ctx, ix.maxTime)
	defer cancel()
	hits, err := ix.run(ctx, WordQuery(query), and, limit, extra)
	if err != nil {
		return nil, err
	}
	if len(hits) == limit {
		return hits, ix.addSnippets(ctx, query, hits)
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
	return hits, ix.addSnippets(ctx, query, hits)
}

// addSnippets reads one body at a time, so that the only database connection is free while it is searched.
func (ix *Index) addSnippets(ctx context.Context, query string, hits []Hit) error {
	for i := range hits {
		h := &hits[i]
		var body string
		err := ix.db.QueryRowContext(ctx, `SELECT body FROM page_search WHERE rowid = ? AND page_id = ?`, h.row, h.PageID).Scan(&body)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		text, match, _ := Excerpt(body, query)
		switch {
		case match != nil:
			h.Snippet = text[:match[0]] + "\x02" + text[match[0]:match[1]] + "\x03" + text[match[1]:]
		case !h.TitleMatch:
			h.Snippet = text
		}
	}
	return nil
}

func (ix *Index) run(ctx context.Context, expr, and string, limit int, extra []any) ([]Hit, error) {
	rows, err := ix.db.QueryContext(ctx, `
		SELECT rowid, page_id,
		       rowid IN (SELECT rowid FROM page_search WHERE title MATCH ?1) AS tm,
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
		if err := rows.Scan(&h.row, &h.PageID, &h.TitleMatch, &h.Rank); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	return hits, rows.Err()
}

// MatchQuery turns user text into an FTS5 expression of quoted prefix terms, ANDed, so no FTS syntax passes through.
func MatchQuery(user string) string { return matchAll(user, "*") }

// matchAll ANDs the user's words, each as every spelling it stands for.
func matchAll(user, suffix string) string {
	terms := matchTerms(user)
	for i, term := range terms {
		forms := strokeForms(term)
		for j, f := range forms {
			forms[j] = `"` + strings.ReplaceAll(f, `"`, `""`) + `"` + suffix
		}
		terms[i] = strings.Join(forms, " OR ")
		if len(forms) > 1 {
			terms[i] = "(" + terms[i] + ")"
		}
	}
	return strings.Join(terms, " AND ")
}

const maxStrokes = 2

// strokeForms lists term with each d that starts a token also written đ, which the index keeps apart, for the first maxStrokes of them.
func strokeForms(term string) []string {
	forms, inToken, strokes := []string{term}, false, 0
	for i, r := range term {
		letter := unicode.In(r, unicode.L, unicode.N, unicode.Co)
		if stroked, ok := strokeOf[r]; ok && !inToken && strokes < maxStrokes {
			for _, f := range forms {
				at := len(f) - len(term) + i
				forms = append(forms, f[:at]+stroked+f[at+1:])
			}
			strokes++
		}
		inToken = letter || inToken && strings.ContainsRune(joiningAccents, r)
	}
	return forms
}

var strokeOf = map[rune]string{'d': "đ", 'D': "Đ"}

// matchTerms lists the usable words of the user's text, up to maxTerms tokens in all.
// A word that the index reads like an earlier one is dropped.
func matchTerms(user string) []string {
	var terms []string
	// Control runes become separators; a NUL would end the FTS expression mid-string.
	user = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, user)
	user = strings.Join(strings.Fields(user), " ")
	if utf8.RuneCountInString(user) > maxQueryRunes {
		user = string([]rune(user)[:maxQueryRunes])
	}
	seen := map[string]bool{}
	left := maxTerms
	for _, f := range strings.Fields(user) {
		if left == 0 {
			break
		}
		// A term with no letter or digit tokenizes to nothing, and an empty phrase is an FTS error.
		f, n := firstTokens(f, left)
		key := tokenKey(f)
		if n == 0 || seen[key] {
			continue
		}
		seen[key] = true
		left -= n
		terms = append(terms, f)
	}
	return terms
}

func tokenKey(s string) string {
	return strings.Join(strings.FieldsFunc(strings.Map(indexRune, s), func(r rune) bool {
		return !unicode.In(r, unicode.L, unicode.N, unicode.M, unicode.Co)
	}), " ")
}

// firstTokens cuts s before token limit+1 and returns how many it kept, splitting as FTS5's unicode61 does.
func firstTokens(s string, limit int) (string, int) {
	n, inToken := 0, false
	for i, r := range s {
		switch {
		case unicode.In(r, unicode.L, unicode.N, unicode.Co):
			if !inToken && n == limit {
				return s[:i], n
			}
			if !inToken {
				n, inToken = n+1, true
			}
		case !strings.ContainsRune(joiningAccents, r):
			inToken = false
		}
	}
	return s, n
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

// WordQuery is MatchQuery for whole words only.
func WordQuery(user string) string { return matchAll(user, "") }
