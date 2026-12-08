package web

import (
	"errors"
	"log"
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// Public links are served without a session. Content still comes only from the content origin
// under short-lived signed tokens, so after a revoke an open tab keeps working until its token expires.

func publicHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Referrer-Policy", "no-referrer") // the link token is in the path
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
}

// publicPage resolves the link or answers 404 itself; nothing tells a revoked link from a wrong one.
func (h pageHandlers) publicPage(w http.ResponseWriter, r *http.Request) (pages.PublicPage, bool) {
	publicHeaders(w)
	p, err := h.d.Pages.PublicPage(r.Context(), r.PathValue("token"))
	if err == nil {
		return p, true
	}
	if !errors.Is(err, pages.ErrNotFound) {
		log.Printf("public link: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return p, false
	}
	if r.Header.Get("X-Requested-With") == "fetch" {
		http.Error(w, "page not found", http.StatusNotFound)
		return p, false
	}
	// No user and no CSRF token: the layout then renders no header and no write controls.
	render(w, "error", "layout", http.StatusNotFound, viewData{Title: "Not found", Status: http.StatusNotFound, Msg: "this link is not active"})
	return p, false
}

func (h pageHandlers) publicView(w http.ResponseWriter, r *http.Request) {
	p, ok := h.publicPage(w, r)
	if !ok {
		return
	}
	v := viewData{Title: p.Title, Page: pages.Page{Title: p.Title, LiveKind: p.LiveKind}, FrameURL: h.publicFrameURL(p.ID, p.CurrentVersion),
		RefreshMs: refreshMs(h.d.Cfg.ContentTokenTTL), PublicToken: r.PathValue("token"), Board: p.LiveKind == "board"}
	render(w, "public", "layout", http.StatusOK, v)
}

func (h pageHandlers) publicFrameURLJSON(w http.ResponseWriter, r *http.Request) {
	if p, ok := h.publicPage(w, r); ok {
		writeFrameURL(w, h.publicFrameURL(p.ID, p.CurrentVersion))
	}
}

func (h pageHandlers) setPublicLink(r *http.Request, u auth.User, id string) error {
	if r.PostFormValue("on") == "1" {
		_, err := h.d.Pages.EnablePublicLink(r.Context(), u, id)
		return err
	}
	return h.d.Pages.DisablePublicLink(r.Context(), u, id)
}
