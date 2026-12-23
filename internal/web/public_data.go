package web

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
)

func (h pageHandlers) askExposed(w http.ResponseWriter, r *http.Request, e *dashboard.PublicDataError) {
	lang := reqLang(r)
	a := audienceView{Title: "share-dialog.show_dashboard_data", Exposed: i18n.T(lang, "share-dialog.dashboard_data_public_0", e.Sources(lang)), Hash: e.Hash}
	switch {
	case e.Change:
		a.Exposed, a.Dialog = i18n.T(lang, "history-dialog.restore_shows_data_0", e.Sources(lang)), "history"
	case e.Restore:
		a.Title, a.Exposed = "sites.restore_shows_data", i18n.T(lang, "sites.restore_shows_data_0", e.Sources(lang))
		if g := e.Audience; g != nil {
			a.Users, a.Pages = g.Users, g.Pages
		}
	case e.Site:
		a.Title, a.Exposed, a.Back = "sites.show_dashboard_data", i18n.T(lang, "sites.dashboard_data_public_0", e.Sources(lang)), "/sites/"+r.PathValue("sid")
	}
	h.askConfirm(w, r, map[string]any{"error": a.Exposed, "confirm": e.Hash}, a)
}

func (h siteHandlers) writeSite(r *http.Request, u auth.User, id int64, p pages.SitePatch) error {
	if err := dashboard.ConfirmSite(r.Context(), h.d.Live, h.d.Pages, u, id, p, r.PostFormValue("confirm")); err != nil {
		return err
	}
	_, err := h.d.Pages.WriteSite(r.Context(), u, id, p)
	return err
}
