package web

import (
	"cmp"
	"encoding/json"
	"log"
	"net/http"
	"net/url"

	"teampages/internal/i18n"
	"teampages/internal/pages"
)

type audienceView struct {
	Action, Back string
	Fields       url.Values
	Users, Pages int
	Title        string
	Exposed      string
	Hash         string
	HTMX         bool
	Dialog       string
}

func (h pageHandlers) askAudience(w http.ResponseWriter, r *http.Request, g *pages.AudienceError) {
	h.askConfirm(w, r, map[string]any{"error": i18n.LocalizePage(g, reqLang(r)), "added_users": g.Users, "added_pages": g.Pages, "confirm": g.Hash},
		audienceView{Title: "tree.widen_access", Users: g.Users, Pages: g.Pages, Hash: g.Hash})
}

func (h pageHandlers) askConfirm(w http.ResponseWriter, r *http.Request, answer map[string]any, a audienceView) {
	if r.Header.Get("X-Requested-With") == "fetch" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		if err := json.NewEncoder(w).Encode(answer); err != nil {
			log.Printf("audience confirm: %v", err)
		}
		return
	}
	v := h.data(r, "title.error")
	a.Action, a.Back, a.Fields, a.HTMX = r.URL.Path, cmp.Or(a.Back, "/a/"+url.PathEscape(r.PathValue("id"))), url.Values{}, r.Header.Get("HX-Request") == "true"
	a.Dialog = cmp.Or(a.Dialog, "share")
	v.Audience = &a
	for k, vals := range r.PostForm {
		if k != "csrf" && k != "confirm" {
			v.Audience.Fields[k] = vals
		}
	}
	if v.Audience.HTMX {
		render(w, "error", "audience-confirm", http.StatusOK, v)
		return
	}
	render(w, "error", "layout", http.StatusConflict, v)
}
