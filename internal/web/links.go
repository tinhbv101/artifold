package web

import (
	"net/http"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/pages"
)

// embedFrameURL signs a view-only frame URL of p's current version for an embed in another page.
func (h pageHandlers) embedFrameURL(w http.ResponseWriter, r *http.Request, p pages.Page, u auth.User) {
	if !fromAppShell(r, h.d.Cfg.AppOrigin) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	if p.DeletedAt != nil {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: p.ID, Version: p.CurrentVersion,
		Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL), UserID: u.ID, Session: u.Session, View: true,
		Shell: h.d.Pages.ShellVersion(p.ID, p.CurrentVersion)})
	writeFrameJSON(w, map[string]any{"url": content.URL(h.d.Cfg.ContentOrigin, tok, "index.html"), "title": p.Title})
}

// fromAppShell reports whether r is a script request from the app's own pages, never from a content frame.
func fromAppShell(r *http.Request, appOrigin string) bool {
	if r.Header.Get("X-Requested-With") != "fetch" {
		return false
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return false
	}
	origin := r.Header.Get("Origin")
	return origin == "" || origin == appOrigin
}
