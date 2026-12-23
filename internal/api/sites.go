package api

import (
	"net/http"
	"strconv"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
)

type siteEntryJSON struct {
	PageID    string          `json:"page_id"`
	Title     string          `json:"title"`
	Label     string          `json:"label"`
	Slug      string          `json:"slug"`
	Available bool            `json:"available"`
	Children  []siteEntryJSON `json:"children,omitempty"`
}

type siteJSON struct {
	ID        int64           `json:"id"`
	Slug      string          `json:"slug"`
	Title     string          `json:"title"`
	Theme     string          `json:"theme"`
	Accent    string          `json:"accent"`
	Home      string          `json:"home"`
	Published bool            `json:"published"`
	URL       string          `json:"url"`
	UpdatedAt string          `json:"updated_at"`
	Nav       []siteEntryJSON `json:"nav"`
}

type siteIn struct {
	Slug      *string          `json:"slug"`
	Title     *string          `json:"title"`
	Theme     *string          `json:"theme"`
	Accent    *string          `json:"accent"`
	Home      *string          `json:"home"`
	Published *bool            `json:"published"`
	Nav       *[]pages.SiteNav `json:"nav"`
	Confirm   string           `json:"confirm"`
}

func (in siteIn) patch() pages.SitePatch {
	return pages.SitePatch{Slug: in.Slug, Title: in.Title, Theme: in.Theme, Accent: in.Accent, Home: in.Home, Published: in.Published, Nav: in.Nav}
}

func toSiteEntries(es []pages.SiteEntry) []siteEntryJSON {
	out := make([]siteEntryJSON, len(es))
	for i, e := range es {
		out[i] = siteEntryJSON{PageID: e.PageID, Title: e.Title, Label: e.Label, Slug: e.Slug, Available: e.Available, Children: toSiteEntries(e.Children)}
	}
	return out
}

func (a api) siteOut(s pages.Site) siteJSON {
	return siteJSON{ID: s.ID, Slug: s.Slug, Title: s.Title, Theme: s.Theme, Accent: s.Accent, Home: s.Home, Published: s.Published,
		URL: strings.TrimSuffix(a.d.Cfg.AppOrigin, "/") + "/s/" + s.Slug + "/", UpdatedAt: ts(s.UpdatedAt), Nav: toSiteEntries(s.Nav)}
}

func siteID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil {
		return 0, pages.ErrNotFound
	}
	return id, nil
}

func (a api) listSites(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Pages.Sites(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	out := make([]siteJSON, len(list))
	for i, s := range list {
		out[i] = a.siteOut(s)
	}
	return http.StatusOK, map[string]any{"sites": out}, nil
}

func (a api) getSite(r *http.Request, u auth.User) (int, any, error) {
	id, err := siteID(r)
	if err != nil {
		return 0, nil, err
	}
	s, err := a.d.Pages.GetSite(r.Context(), u, id)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, a.siteOut(s), nil
}

func (a api) writeSite(create bool) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		var id int64
		status := http.StatusCreated
		if !create {
			var err error
			if id, err = siteID(r); err != nil {
				return 0, nil, err
			}
			status = http.StatusOK
		}
		var in siteIn
		if err := readJSON(r, &in); err != nil {
			return 0, nil, err
		}
		if err := dashboard.ConfirmSite(r.Context(), a.d.Live, a.d.Pages, u, id, in.patch(), in.Confirm); err != nil {
			return 0, nil, err
		}
		s, err := a.d.Pages.WriteSite(r.Context(), u, id, in.patch())
		if err != nil {
			return 0, nil, err
		}
		return status, a.siteOut(s), nil
	}
}

func (a api) deleteSite(r *http.Request, u auth.User) (int, any, error) {
	id, err := siteID(r)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.DeleteSite(r.Context(), u, id)
}

func (a api) siteRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/sites", j(a.listSites))
	mux.Handle("POST /api/v1/sites", j(a.writeSite(true)))
	mux.Handle("GET /api/v1/sites/{sid}", j(a.getSite))
	mux.Handle("PATCH /api/v1/sites/{sid}", j(a.writeSite(false)))
	mux.Handle("DELETE /api/v1/sites/{sid}", j(a.deleteSite))
}
