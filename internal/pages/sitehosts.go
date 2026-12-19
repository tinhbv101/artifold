package pages

import (
	"context"
	"database/sql"
	"errors"
	"slices"
)

// keepOldSlug reserves site id's current slug for its owner before a rename, so old links keep pointing at the site.
func keepOldSlug(ctx context.Context, tx *sql.Tx, id, ownerID int64) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO site_slugs(slug, owner_id, site_id) SELECT slug, ?, id FROM sites WHERE id = ?
		ON CONFLICT(slug) DO UPDATE SET owner_id = excluded.owner_id, site_id = excluded.site_id`, ownerID, id)
	return err
}

// RenamedSite finds the current slug of the published site that used to answer at oldSlug.
func (s *Service) RenamedSite(ctx context.Context, oldSlug string) (string, bool, error) {
	if !siteSlugRe.MatchString(oldSlug) {
		return "", false, nil
	}
	var slug string
	err := s.db.QueryRowContext(ctx, `SELECT s.slug FROM site_slugs o JOIN sites s ON s.id = o.site_id WHERE o.slug = ? AND s.published = 1`, oldSlug).Scan(&slug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return slug, err == nil, err
}

// MapSiteHosts pins each TP_SITE_HOSTS slug to its site id once, at startup. A slug with no site maps to 0:
// that host serves nothing, and nobody may claim the slug until the mapping is fixed and the server restarted.
func (s *Service) MapSiteHosts(ctx context.Context, hosts map[string]string) (map[string]int64, error) {
	ids, slugs := map[string]int64{}, map[string]int64{}
	for host, slug := range hosts {
		var id int64
		err := s.db.QueryRowContext(ctx, `SELECT id FROM sites WHERE slug = ?1
			UNION ALL SELECT site_id FROM site_slugs WHERE slug = ?1 AND site_id IS NOT NULL LIMIT 1`, slug).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		ids[host], slugs[slug] = id, id
	}
	s.hostsMu.Lock()
	s.mappedSlugs, s.mappedHosts = slugs, ids
	s.hostsMu.Unlock()
	return ids, nil
}

// HostsOf lists the custom hosts pinned to site id.
func (s *Service) HostsOf(id int64) []string {
	s.hostsMu.Lock()
	defer s.hostsMu.Unlock()
	var out []string
	for host, pinned := range s.mappedHosts {
		if pinned == id && id > 0 {
			out = append(out, host)
		}
	}
	slices.Sort(out)
	return out
}

func (s *Service) mappedSlug(slug string) (int64, bool) {
	s.hostsMu.Lock()
	defer s.hostsMu.Unlock()
	id, ok := s.mappedSlugs[slug]
	return id, ok
}

// PublishedSiteByID loads a published site by its pinned id, for a custom host.
func (s *Service) PublishedSiteByID(ctx context.Context, id int64) (Site, error) {
	if id <= 0 {
		return Site{}, ErrNotFound
	}
	return s.loadSite(ctx, `id = ? AND published = 1`, true, id)
}

// deleteSite removes site id and keeps all its slugs reserved for its owner.
func (s *Service) deleteSite(ctx context.Context, slug string, ownerID, id int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO site_slugs(slug, owner_id, site_id) VALUES (?, ?, NULL) ON CONFLICT(slug) DO UPDATE SET owner_id = excluded.owner_id, site_id = NULL`, []any{slug, ownerID}},
		{`UPDATE site_slugs SET site_id = NULL WHERE site_id = ?`, []any{id}},
		{`DELETE FROM sites WHERE id = ?`, []any{id}},
	} {
		if _, err := tx.ExecContext(ctx, q.sql, q.args...); err != nil {
			return err
		}
	}
	return tx.Commit()
}
