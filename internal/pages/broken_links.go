package pages

import (
	"context"

	"teampages/internal/auth"
)

// States of a broken link. A page that is missing, purged or closed to the reader is always LinkClosed.
const (
	LinkClosed  = "closed"
	LinkTrashed = "trash"
	LinkBlock   = "block"
)

const maxBrokenLinks = 500

// BrokenLink is a link from a page the reader may edit. TargetTitle is set only for a target the reader may see: their
// own page in the trash, or an open page that lost the shared block.
type BrokenLink struct {
	PageID, PageTitle     string
	TargetID, TargetTitle string
	State                 string
}

// BrokenLinks holds at most 500 links; More says that others were left out.
type BrokenLinks struct {
	Links []BrokenLink
	More  bool
}

const brokenLinksQuery = `WITH mine(id) AS (SELECT page_id FROM page_access WHERE user_id = ?1),
	refs AS (SELECT f.id, f.title, r.to_page, t.title AS target, t.live_kind,
			CASE WHEN t.id IS NULL THEN 'closed' WHEN t.deleted_at IS NOT NULL THEN CASE WHEN t.owner_id = ?1 THEN 'trash' ELSE 'closed' END
				WHEN t.id IN mine THEN 'open' ELSE 'closed' END AS state
		FROM page_refs r JOIN pages f ON f.id = r.from_page LEFT JOIN pages t ON t.id = r.to_page
		WHERE f.deleted_at IS NULL AND f.id IN (SELECT page_id FROM page_access WHERE user_id = ?1 AND rank >= 2))
	SELECT id, title, to_page, CASE state WHEN 'trash' THEN target ELSE '' END, state FROM refs WHERE state <> 'open'
	UNION
	SELECT x.id, x.title, x.to_page, x.target, 'block' FROM refs x
		JOIN live_records l ON l.page_id = x.id AND l.coll = 'blocks' AND l.deleted = 0 AND json_valid(l.data)
		WHERE x.state = 'open' AND json_extract(l.data, '$.type') = 'embed' AND json_extract(l.data, '$.page') = x.to_page AND json_extract(l.data, '$.block') <> ''
			AND (x.live_kind <> 'doc' OR EXISTS (SELECT 1 FROM live_stores s WHERE s.page_id = x.to_page AND s.seq > 0)
				AND NOT EXISTS (SELECT 1 FROM live_records b WHERE b.page_id = x.to_page AND b.coll = 'blocks' AND b.id = json_extract(l.data, '$.block') AND b.deleted = 0))
	ORDER BY 2, 1, 5, 3 LIMIT ?2`

// BrokenLinks lists the internal links that do not open for u, from untrashed pages u may edit. It reads the links kept at
// each page's last save and never fetches an outside address.
func (s *Service) BrokenLinks(ctx context.Context, u auth.User) (BrokenLinks, error) {
	if u.External {
		return BrokenLinks{}, nil
	}
	rows, err := s.db.QueryContext(ctx, brokenLinksQuery, u.ID, maxBrokenLinks+1)
	if err != nil {
		return BrokenLinks{}, err
	}
	defer rows.Close()
	var out BrokenLinks
	for rows.Next() {
		var l BrokenLink
		if err := rows.Scan(&l.PageID, &l.PageTitle, &l.TargetID, &l.TargetTitle, &l.State); err != nil {
			return BrokenLinks{}, err
		}
		if len(out.Links) == maxBrokenLinks {
			out.More = true
			break
		}
		out.Links = append(out.Links, l)
	}
	return out, rows.Err()
}
