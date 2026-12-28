package pages

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
)

const (
	MaxSiteEntries    = 100
	maxSiteTitleRunes = 100
	maxSiteLabelRunes = 100
)

var (
	siteSlugRe  = regexp.MustCompile(`^[a-z0-9-]{3,40}$`)
	entrySlugRe = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
	SiteThemes  = []string{"light", "dark"}
	SiteAccents = []string{"clay", "blue", "green", "violet", "rose", "slate"}
)

// SiteNav is one navigation entry as written; Children may hold one more level, without children of their own.
type SiteNav struct {
	PageID   string    `json:"page_id"`
	Label    string    `json:"label,omitempty"`
	Slug     string    `json:"slug,omitempty"`
	Children []SiteNav `json:"children,omitempty"`
}

// SitePatch changes only the fields it sets; Nav replaces the whole navigation.
type SitePatch struct {
	Slug, Title, Theme, Accent, Home *string
	Published                        *bool
	Nav                              *[]SiteNav
}

// Site is a group of one owner's pages published together. Gen is the public grant's generation:
// content tokens issued through the site carry it, and every publish issues a new one.
type Site struct {
	ID, OwnerID                      int64
	Slug, Title, Theme, Accent, Home string
	Published                        bool
	Gen                              int64
	UpdatedAt                        time.Time
	Nav                              []SiteEntry
}

// SiteEntry is a navigation entry with its page; Available is false for trashed pages and pages the site owner no longer owns.
type SiteEntry struct {
	PageID, Label, Slug, Title, LiveKind string
	Version                              int
	Available                            bool
	Children                             []SiteEntry
}

func (e SiteEntry) Name() string { return cmp.Or(e.Label, e.Title) }

// Path is the entry's address inside the site: its slug, or else its page ID.
func (e SiteEntry) Path() string { return cmp.Or(e.Slug, e.PageID) }

// Entries lists every entry in navigation order, children after their parent.
func (s Site) Entries() []SiteEntry {
	var out []SiteEntry
	for _, e := range s.Nav {
		out = append(out, e)
		out = append(out, e.Children...)
	}
	return out
}

// Entry finds an entry by slug, then by page ID.
func (s Site) Entry(key string) (SiteEntry, bool) {
	all := s.Entries()
	if i := slices.IndexFunc(all, func(e SiteEntry) bool { return e.Slug != "" && e.Slug == key }); i >= 0 {
		return all[i], true
	}
	i := slices.IndexFunc(all, func(e SiteEntry) bool { return e.PageID == key })
	if i < 0 {
		return SiteEntry{}, false
	}
	return all[i], true
}

// HomeEntry is the home page, or the first entry when the home page is not listed.
func (s Site) HomeEntry() (SiteEntry, bool) {
	if e, ok := s.Entry(s.Home); ok && s.Home != "" {
		return e, true
	}
	all := s.Entries()
	if len(all) == 0 {
		return SiteEntry{}, false
	}
	return all[0], true
}

func (s *Service) Sites(ctx context.Context, u auth.User) ([]Site, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM sites WHERE owner_id = ? ORDER BY updated_at DESC, id DESC`, u.ID)
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Site, 0, len(ids))
	for _, id := range ids {
		st, err := s.GetSite(ctx, u, id)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

// GetSite returns a site its owner asks for; anyone else gets ErrNotFound.
func (s *Service) GetSite(ctx context.Context, u auth.User, id int64) (Site, error) {
	return s.loadSite(ctx, `id = ? AND owner_id = ?`, false, id, u.ID)
}

// PreviewSite is GetSite listing only the pages a visitor would see.
func (s *Service) PreviewSite(ctx context.Context, u auth.User, id int64) (Site, error) {
	return s.loadSite(ctx, `id = ? AND owner_id = ?`, true, id, u.ID)
}

// PublishedSite resolves a public site address; only available pages are listed.
func (s *Service) PublishedSite(ctx context.Context, slug string) (Site, error) {
	if !siteSlugRe.MatchString(slug) {
		return Site{}, ErrNotFound
	}
	return s.loadSite(ctx, `slug = ? AND published = 1`, true, slug)
}

func (s *Service) loadSite(ctx context.Context, where string, public bool, args ...any) (Site, error) {
	var st Site
	var updated int64
	err := s.db.QueryRowContext(ctx, `SELECT id, owner_id, slug, title, theme, accent, home_page, published, gen, updated_at FROM sites WHERE `+where, args...).
		Scan(&st.ID, &st.OwnerID, &st.Slug, &st.Title, &st.Theme, &st.Accent, &st.Home, &st.Published, &st.Gen, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Site{}, ErrNotFound
	}
	if err != nil {
		return Site{}, err
	}
	st.UpdatedAt = time.Unix(updated, 0).UTC()
	st.Nav, err = s.siteNav(ctx, st, public)
	return st, err
}

func (s *Service) siteNav(ctx context.Context, st Site, public bool) ([]SiteEntry, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT e.id, COALESCE(e.parent_id, 0), e.page_id, e.label, COALESCE(e.slug, ''),
		p.title, p.live_kind, p.current_version, p.deleted_at IS NULL AND p.owner_id = ?
		FROM site_pages e JOIN pages p ON p.id = e.page_id WHERE e.site_id = ? ORDER BY e.position, e.id`, st.OwnerID, st.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var nav []SiteEntry
	top := map[int64]int{}
	for rows.Next() {
		var id, parent int64
		var e SiteEntry
		if err := rows.Scan(&id, &parent, &e.PageID, &e.Label, &e.Slug, &e.Title, &e.LiveKind, &e.Version, &e.Available); err != nil {
			return nil, err
		}
		if public && !e.Available {
			continue
		}
		if i, ok := top[parent]; ok && parent != 0 {
			nav[i].Children = append(nav[i].Children, e)
			continue
		}
		top[id] = len(nav)
		nav = append(nav, e)
	}
	return nav, rows.Err()
}

// WriteSite creates a site (id 0, Slug and Title required) or changes one its owner holds.
// Only pages the caller owns can be added; a published site serves them publicly without their own public link.
func (s *Service) WriteSite(ctx context.Context, u auth.User, id int64, p SitePatch) (Site, error) {
	cur := Site{Theme: SiteThemes[0], Accent: SiteAccents[0]}
	if id != 0 {
		var err error
		if cur, err = s.GetSite(ctx, u, id); err != nil {
			return Site{}, err
		}
	} else if p.Slug == nil || p.Title == nil {
		return Site{}, fmt.Errorf("%w: cần địa chỉ và tên trang web", ErrInvalid)
	}
	next, err := applySitePatch(cur, p)
	if err != nil {
		return Site{}, err
	}
	oldPages := entryPages(cur.Entries())
	var nav []SiteNav
	if p.Nav != nil {
		if nav, err = s.checkNav(ctx, u, *p.Nav, oldPages); err != nil {
			return Site{}, err
		}
	}
	newPages := oldPages
	if p.Nav != nil {
		newPages = navPages(nav)
	}
	if next.Home != "" && !slices.Contains(newPages, next.Home) {
		if p.Home != nil && *p.Home != "" {
			return Site{}, fmt.Errorf("%w: trang chủ phải nằm trong danh sách trang", ErrInvalid)
		}
		next.Home = ""
	}
	if next.Home == "" && len(newPages) > 0 {
		next.Home = newPages[0]
	}
	publish := p.Published != nil && *p.Published && !cur.Published
	unpublish := p.Published != nil && !*p.Published && cur.Published
	if id, err = s.saveSite(ctx, u, id, next, nav, p.Nav != nil, publish, unpublish); err != nil {
		return Site{}, err
	}
	added, removed := diffPages(oldPages, newPages)
	details := map[string]any{"site": next.Slug}
	for _, pid := range added {
		s.audit(ctx, u.ID, "site_add", pid, details)
	}
	for _, pid := range removed {
		s.accessChanged(pid)
		s.audit(ctx, u.ID, "site_remove", pid, details)
	}
	switch {
	case publish:
		s.audit(ctx, u.ID, "site_publish", "", details)
	case unpublish:
		for _, pid := range oldPages {
			s.accessChanged(pid)
		}
		s.audit(ctx, u.ID, "site_unpublish", "", details)
	}
	return s.GetSite(ctx, u, id)
}

// OnPublishedSite tells whether a published site of the page's owner lists the page, also while it is in the trash.
func (s *Service) OnPublishedSite(ctx context.Context, id string) (bool, error) {
	var listed bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM site_pages e JOIN sites st ON st.id = e.site_id JOIN pages p ON p.id = e.page_id
		WHERE e.page_id = ? AND st.published = 1 AND st.owner_id = p.owner_id)`, id).Scan(&listed)
	return listed, err
}

// VisitorPage is a page that visitors can open, now or once its link opens.
type VisitorPage struct {
	ID    string
	Owner int64
}

// VisitorPages lists the pages of a live kind that a public link or a published site of their owner shows.
func (s *Service) VisitorPages(ctx context.Context, kind string) ([]VisitorPage, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.owner_id FROM pages p WHERE p.live_kind = ? AND p.deleted_at IS NULL
		AND (EXISTS (SELECT 1 FROM page_links l WHERE l.page_id = p.id AND (l.expires_at IS NULL OR l.expires_at > ?))
			OR EXISTS (SELECT 1 FROM site_pages e JOIN sites st ON st.id = e.site_id WHERE e.page_id = p.id AND st.published = 1 AND st.owner_id = p.owner_id))
		ORDER BY p.id`, kind, s.now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VisitorPage
	for rows.Next() {
		var p VisitorPage
		if err := rows.Scan(&p.ID, &p.Owner); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// SitePagesOpened lists the pages the change would newly serve to visitors, as the patch names them.
func (s *Service) SitePagesOpened(ctx context.Context, u auth.User, id int64, p SitePatch) ([]string, error) {
	var cur Site
	if id != 0 {
		var err error
		if cur, err = s.GetSite(ctx, u, id); err != nil {
			return nil, err
		}
	}
	if p.Published != nil && !*p.Published || p.Published == nil && !cur.Published {
		return nil, nil
	}
	old := entryPages(cur.Entries())
	next := old
	if p.Nav != nil {
		next = navPages(*p.Nav)
	}
	if cur.Published {
		next, _ = diffPages(old, next)
	}
	return next, nil
}

func applySitePatch(st Site, p SitePatch) (Site, error) {
	if p.Slug != nil {
		if !siteSlugRe.MatchString(*p.Slug) {
			return Site{}, fmt.Errorf("%w: địa chỉ dài 3–40 ký tự, chỉ gồm a-z, 0-9 và dấu gạch ngang", ErrInvalid)
		}
		st.Slug = *p.Slug
	}
	if p.Title != nil {
		t := strings.TrimSpace(*p.Title)
		if n := utf8.RuneCountInString(t); n == 0 || n > maxSiteTitleRunes {
			return Site{}, fmt.Errorf("%w: tên trang web dài 1–%d ký tự", ErrInvalid, maxSiteTitleRunes)
		}
		st.Title = t
	}
	if p.Theme != nil {
		if !slices.Contains(SiteThemes, *p.Theme) {
			return Site{}, fmt.Errorf("%w: giao diện phải là light hoặc dark", ErrInvalid)
		}
		st.Theme = *p.Theme
	}
	if p.Accent != nil {
		if !slices.Contains(SiteAccents, *p.Accent) {
			return Site{}, fmt.Errorf("%w: màu nhấn phải là một trong %s", ErrInvalid, strings.Join(SiteAccents, ", "))
		}
		st.Accent = *p.Accent
	}
	if p.Home != nil {
		st.Home = *p.Home
	}
	return st, nil
}

// checkNav trims and validates a navigation tree; pages not already in the site must be the caller's and untrashed.
func (s *Service) checkNav(ctx context.Context, u auth.User, nav []SiteNav, kept []string) ([]SiteNav, error) {
	seenPage, seenSlug := map[string]bool{}, map[string]bool{}
	count := 0
	var check func(list []SiteNav, depth int) ([]SiteNav, error)
	check = func(list []SiteNav, depth int) ([]SiteNav, error) {
		out := make([]SiteNav, 0, len(list))
		for _, n := range list {
			if count++; count > MaxSiteEntries {
				return nil, fmt.Errorf("%w: tối đa %d trang mỗi trang web", ErrInvalid, MaxSiteEntries)
			}
			if depth > 1 && len(n.Children) > 0 {
				return nil, fmt.Errorf("%w: menu chỉ lồng được một cấp", ErrInvalid)
			}
			if seenPage[n.PageID] {
				return nil, fmt.Errorf("%w: một trang chỉ có mặt một lần", ErrInvalid)
			}
			seenPage[n.PageID] = true
			n.Label, n.Slug = strings.TrimSpace(n.Label), strings.TrimSpace(n.Slug)
			if utf8.RuneCountInString(n.Label) > maxSiteLabelRunes {
				return nil, fmt.Errorf("%w: nhãn dài tối đa %d ký tự", ErrInvalid, maxSiteLabelRunes)
			}
			if n.Slug != "" && (!entrySlugRe.MatchString(n.Slug) || seenSlug[n.Slug]) {
				return nil, fmt.Errorf("%w: đường dẫn trang %q không hợp lệ hoặc bị trùng", ErrInvalid, n.Slug)
			}
			seenSlug[n.Slug] = n.Slug != ""
			if !slices.Contains(kept, n.PageID) {
				if err := s.ownLivePage(ctx, u, n.PageID); err != nil {
					return nil, err
				}
			}
			var err error
			if n.Children, err = check(n.Children, depth+1); err != nil {
				return nil, err
			}
			out = append(out, n)
		}
		return out, nil
	}
	return check(nav, 1)
}

func (s *Service) ownLivePage(ctx context.Context, u auth.User, pageID string) error {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT owner_id = ? AND deleted_at IS NULL FROM pages WHERE id = ?`, u.ID, pageID).Scan(&ok)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !ok) {
		return fmt.Errorf("%w: chỉ thêm được trang của chính bạn (%s)", ErrInvalid, pageID)
	}
	return err
}

func (s *Service) saveSite(ctx context.Context, u auth.User, id int64, st Site, nav []SiteNav, setNav, publish, unpublish bool) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var taken bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM sites WHERE slug = ?1 AND id != ?2)
		OR EXISTS (SELECT 1 FROM site_slugs WHERE slug = ?1 AND owner_id != ?3)`, st.Slug, id, u.ID).Scan(&taken); err != nil {
		return 0, err
	}
	if pinned, ok := s.mappedSlug(st.Slug); ok && (pinned == 0 || pinned != id) {
		taken = true
	}
	if taken {
		return 0, fmt.Errorf("%w: địa chỉ %q đã có trang web khác dùng", ErrInvalid, st.Slug)
	}
	now := s.now().Unix()
	if id == 0 {
		gen, err := newLinkGen()
		if err != nil {
			return 0, err
		}
		err = tx.QueryRowContext(ctx, `INSERT INTO sites(owner_id, slug, title, theme, accent, home_page, gen, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, u.ID, st.Slug, st.Title, st.Theme, st.Accent, st.Home, gen, now, now).Scan(&id)
		if err != nil {
			return 0, err
		}
	} else if err := keepOldSlug(ctx, tx, id, u.ID); err != nil {
		return 0, err
	} else if _, err := tx.ExecContext(ctx, `UPDATE sites SET slug = ?, title = ?, theme = ?, accent = ?, home_page = ?, updated_at = ? WHERE id = ?`,
		st.Slug, st.Title, st.Theme, st.Accent, st.Home, now, id); err != nil {
		return 0, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_slugs WHERE slug = ?`, st.Slug); err != nil {
		return 0, err
	}
	if setNav {
		if err := writeNav(ctx, tx, id, nav); err != nil {
			return 0, err
		}
		var foreign bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM site_pages e JOIN pages p ON p.id = e.page_id WHERE e.site_id = ? AND p.owner_id <> ?)`, id, u.ID).Scan(&foreign); err != nil {
			return 0, err
		}
		if foreign {
			return 0, ErrForbidden
		}
	}
	switch {
	case publish:
		gen, err := newLinkGen()
		if err != nil {
			return 0, err
		}
		_, err = tx.ExecContext(ctx, `UPDATE sites SET published = 1, gen = ? WHERE id = ?`, gen, id)
		if err != nil {
			return 0, err
		}
	case unpublish:
		if _, err := tx.ExecContext(ctx, `UPDATE sites SET published = 0 WHERE id = ?`, id); err != nil {
			return 0, err
		}
	}
	return id, tx.Commit()
}

func writeNav(ctx context.Context, tx *sql.Tx, siteID int64, nav []SiteNav) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM site_pages WHERE site_id = ?`, siteID); err != nil {
		return err
	}
	pos := 0
	insert := func(n SiteNav, parent sql.NullInt64) (int64, error) {
		pos++
		var id int64
		err := tx.QueryRowContext(ctx, `INSERT INTO site_pages(site_id, page_id, parent_id, position, label, slug) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
			siteID, n.PageID, parent, pos, n.Label, sql.NullString{String: n.Slug, Valid: n.Slug != ""}).Scan(&id)
		return id, err
	}
	for _, n := range nav {
		id, err := insert(n, sql.NullInt64{})
		if err != nil {
			return err
		}
		for _, c := range n.Children {
			if _, err := insert(c, sql.NullInt64{Int64: id, Valid: true}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) DeleteSite(ctx context.Context, u auth.User, id int64) error {
	st, err := s.GetSite(ctx, u, id)
	if err != nil {
		return err
	}
	if err := s.deleteSite(ctx, st.Slug, u.ID, id); err != nil {
		return err
	}
	if st.Published {
		for _, pid := range entryPages(st.Entries()) {
			s.accessChanged(pid)
		}
		s.audit(ctx, u.ID, "site_unpublish", "", map[string]any{"site": st.Slug})
	}
	return nil
}

func entryPages(es []SiteEntry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.PageID
	}
	return out
}

func navPages(nav []SiteNav) []string {
	var out []string
	for _, n := range nav {
		out = append(out, n.PageID)
		for _, c := range n.Children {
			out = append(out, c.PageID)
		}
	}
	return out
}

func diffPages(old, new []string) (added, removed []string) {
	for _, p := range new {
		if !slices.Contains(old, p) {
			added = append(added, p)
		}
	}
	for _, p := range old {
		if !slices.Contains(new, p) {
			removed = append(removed, p)
		}
	}
	return added, removed
}

// PublicGenValid reports whether a public content token of generation gen may still read the page:
// through its public link, or through a published site of the page's owner that lists it.
func (s *Service) PublicGenValid(ctx context.Context, id string, gen int64) error {
	_, err := s.PublicLiveKind(ctx, id, gen)
	return err
}

const linkOpen = `(l.expires_at IS NULL OR l.expires_at > ?2) AND (l.opens_at IS NULL OR l.opens_at <= ?2)`

// publicGrant is true when page p is readable under generation ?3 at time ?2.
const publicGrant = `(EXISTS (SELECT 1 FROM page_links l WHERE l.page_id = p.id AND l.gen = ?3 AND ` + linkOpen + `)
	OR EXISTS (SELECT 1 FROM site_pages e JOIN sites st ON st.id = e.site_id
		WHERE e.page_id = p.id AND st.gen = ?3 AND st.published = 1 AND st.owner_id = p.owner_id))`

// PublicBody is the text of a plain page version without comments, for site search.
func (s *Service) PublicBody(id string, version int) (string, error) {
	return versionText(s.versionDir(id, version))
}
