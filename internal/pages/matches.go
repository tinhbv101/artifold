package pages

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"teampages/internal/auth"
	"teampages/internal/search"
)

const (
	MatchFile    = "file"
	MatchComment = "comment"
)

// Match is an attachment or comment found by its text. SnippetMatch is the [start, end) byte range of the match in
// Snippet. PageNo is the PDF page of a file's match, 0 when unknown.
type Match struct {
	Kind         string
	PageID       string
	PageTitle    string
	AttachmentID int64
	File         string
	PageNo       int
	Snippet      string
	SnippetMatch []int

	contentType     string
	commentID, root string
	row, at         int64
	whole           bool
}

// Path is where the match opens in the web app.
func (m Match) Path() string {
	page := "/a/" + m.PageID
	file := fmt.Sprintf("%s/attachments/%d", page, m.AttachmentID)
	switch {
	case m.root != "":
		return page + "#thread=" + m.root
	case m.Kind == MatchComment && m.AttachmentID != 0:
		return file + "?comment=" + m.commentID
	case m.Kind == MatchComment:
		return page + "#comments"
	case m.contentType != typePDF:
		return file + "/download"
	case m.PageNo > 0:
		return fmt.Sprintf("%s?page=%d", file, m.PageNo)
	}
	return file
}

// Matches finds attachments and comments by f's query on the pages f lists for u, whole words first, then newest.
// The order depends on nothing u cannot open.
func (s *Service) Matches(ctx context.Context, u auth.User, f ListFilter, limit int) ([]Match, error) {
	prefix, word := search.MatchQuery(f.Query), search.WordQuery(f.Query)
	if prefix == "" || f.Tab == TabTrash {
		return nil, nil
	}
	ps, err := s.queryList(ctx, u, f, Part{IgnorePins: true})
	if err != nil || len(ps) == 0 {
		return nil, err
	}
	titles := make(map[string]string, len(ps))
	ids := make([]string, 0, len(ps))
	for _, p := range ps {
		if p.MyRole >= RoleView {
			titles[p.ID] = p.Title
			ids = append(ids, p.ID)
		}
	}
	in, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	var out []Match
	for _, q := range []struct{ find, body string }{
		{findFiles, `SELECT body FROM file_search WHERE rowid = ?`}, {findComments, `SELECT body FROM comment_search WHERE rowid = ?`},
	} {
		ms, err := s.findMatches(ctx, q.find, prefix, word, string(in), limit)
		if err != nil {
			return nil, err
		}
		if ms, err = s.addExcerpts(ctx, q.body, f.Query, ms); err != nil {
			return nil, err
		}
		out = append(out, ms...)
	}
	for i := range out {
		out[i].PageTitle = titles[out[i].PageID]
	}
	slices.SortStableFunc(out, func(a, b Match) int {
		if a.whole != b.whole {
			if a.whole {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.at, a.at)
	})
	return out[:min(limit, len(out))], nil
}

const findFiles = `
	SELECT 'file', s.rowid, a.page_id, a.id, a.name, a.content_type, '', '', a.created_at AS at,
		s.rowid IN (SELECT rowid FROM file_search WHERE file_search MATCH ?2) AS whole
	FROM file_search s JOIN file_reads r ON r.id = s.rowid
	JOIN attachments a ON a.id = r.attachment_id
	JOIN pages p ON p.id = a.page_id AND p.deleted_at IS NULL
	WHERE file_search MATCH ?1 AND a.page_id IN (SELECT value FROM json_each(?3))
	ORDER BY whole DESC, at DESC, s.rowid DESC LIMIT ?4`

const findComments = `
	SELECT 'comment', s.rowid, r.page_id, coalesce(att.id, 0), coalesce(att.name, ''), '', r.ref, coalesce(root.id, ''),
		coalesce(pc.created_at, gc.created_at, ac.created_at, l.updated_at) AS at,
		s.rowid IN (SELECT rowid FROM comment_search WHERE comment_search MATCH ?2) AS whole
	FROM comment_search s JOIN comment_refs r ON r.id = s.rowid
	JOIN pages p ON p.id = r.page_id AND p.deleted_at IS NULL
	LEFT JOIN page_comments pc ON r.kind = 'page' AND pc.id = CAST(r.ref AS INTEGER) AND pc.page_id = r.page_id
	LEFT JOIN page_guest_comments gc ON r.kind = 'guest' AND gc.id = CAST(r.ref AS INTEGER) AND gc.page_id = r.page_id AND gc.hidden = 0
	LEFT JOIN attachment_comments ac ON r.kind = 'file' AND ac.id = CAST(r.ref AS INTEGER)
	LEFT JOIN attachments att ON att.id = ac.attachment_id AND att.page_id = r.page_id
	LEFT JOIN live_records l ON r.kind = 'live' AND l.page_id = r.page_id AND l.coll = 'comments' AND l.id = r.ref AND l.deleted = 0
	LEFT JOIN live_records root ON root.page_id = l.page_id AND root.coll = 'comments' AND root.deleted = 0
		AND root.id = CASE WHEN json_valid(l.data) THEN coalesce(nullif(json_extract(l.data, '$.parent'), ''), l.id) END
	WHERE comment_search MATCH ?1 AND r.page_id IN (SELECT value FROM json_each(?3))
		AND (pc.id IS NOT NULL OR gc.id IS NOT NULL OR att.id IS NOT NULL OR (root.id IS NOT NULL AND ` + openThread + `))
	ORDER BY whole DESC, at DESC, s.rowid DESC LIMIT ?4`

// openThread is true when the page's runtime shows the thread of root: its kind has comments and what the thread is
// pinned to is still there. A thread on a retro note its writer still hides is left out for everyone.
const openThread = `
	EXISTS (SELECT 1 FROM live_stores ls WHERE ls.page_id = p.id AND ls.kind = p.live_kind)
	AND CASE WHEN json_valid(root.data) THEN json_extract(root.data, '$.gone') IS NOT 1 AND CASE p.live_kind
		WHEN 'board' THEN NOT EXISTS (SELECT 1 FROM live_records e WHERE e.page_id = p.id AND e.coll = 'elements'
			AND e.id = json_extract(root.data, '$.el') AND e.deleted = 0 AND instr(e.data, '"hidden"') > 0)
		WHEN 'design' THEN EXISTS (SELECT 1 FROM live_records e WHERE e.page_id = p.id AND e.coll = 'artboards'
			AND e.id = json_extract(root.data, '$.board') AND e.deleted = 0
			AND CASE WHEN json_valid(e.data) THEN json_extract(e.data, '$.gone') IS NOT 1 ELSE 0 END)
		WHEN 'doc' THEN EXISTS (SELECT 1 FROM live_records e WHERE e.page_id = p.id AND e.coll = 'blocks'
			AND e.id = json_extract(root.data, '$.block') AND e.deleted = 0)
		WHEN 'tasks' THEN EXISTS (SELECT 1 FROM live_records e WHERE e.page_id = p.id AND e.coll = 'cards'
			AND e.id = json_extract(root.data, '$.card') AND e.deleted = 0)
		WHEN 'db' THEN EXISTS (SELECT 1 FROM live_records e WHERE e.page_id = p.id AND e.coll = 'rows'
			AND e.id = json_extract(root.data, '$.row') AND e.deleted = 0)
		ELSE 0 END ELSE 0 END`

func (s *Service) findMatches(ctx context.Context, query, prefix, word, pageIDs string, limit int) ([]Match, error) {
	ctx, cancel := context.WithTimeout(ctx, search.MaxTime)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, query, prefix, word, pageIDs, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Match
	for rows.Next() {
		var m Match
		if err := rows.Scan(&m.Kind, &m.row, &m.PageID, &m.AttachmentID, &m.File, &m.contentType, &m.commentID, &m.root, &m.at, &m.whole); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// addExcerpts reads one body at a time, so that the only database connection is free while it is searched.
func (s *Service) addExcerpts(ctx context.Context, bodyQuery, query string, ms []Match) ([]Match, error) {
	out := ms[:0]
	for _, m := range ms {
		var body string
		err := s.db.QueryRowContext(ctx, bodyQuery, m.row).Scan(&body)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		page := 0
		m.Snippet, m.SnippetMatch, page = search.Excerpt(body, query)
		if m.contentType == typePDF {
			m.PageNo = page
		}
		out = append(out, m)
	}
	return out, nil
}
