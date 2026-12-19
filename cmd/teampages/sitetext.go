package main

import (
	"context"

	"teampages/internal/live"
	"teampages/internal/pages"
)

// siteText gives site search a page's public text: files for plain pages, public records for live ones; never comments or meta.
func siteText(ps *pages.Service, ls *live.Store, kind func(string) (live.Kind, bool)) pages.SiteText {
	return func(ctx context.Context, e pages.SiteEntry) (string, error) {
		if e.LiveKind == "" {
			return ps.PublicBody(e.PageID, e.Version)
		}
		k, ok := kind(e.LiveKind)
		if !ok {
			return "", nil
		}
		seq, recs, err := ls.Snapshot(ctx, e.PageID)
		if err != nil {
			return "", err
		}
		if seq == 0 && k.ParseSeed != nil {
			if recs, err = seedRecords(ps.FileOnDisk(e.PageID, e.Version, k.SeedFile), k); err != nil {
				return "", err
			}
		}
		return k.PublicText(recs), nil
	}
}
