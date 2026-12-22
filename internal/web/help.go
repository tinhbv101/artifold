package web

import (
	"log"
	"net/http"

	"teampages/internal/help"
	"teampages/internal/i18n"
)

type helpHandlers struct{ pageHandlers }

func (h helpHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /help", read(h.index))
	mux.Handle("GET /help/{slug}", read(h.article))
	mux.Handle("POST /tours/{tour}/done", write(h.finishTour))
	mux.Handle("POST /tours/restart", write(h.restartTours))
}

type helpView struct {
	viewData
	Sections []help.Section
	Article  *help.Article
	Hits     []help.Hit
}

type helpRef struct{ Slug, Title string }

func helpRefFunc(lang string) func(slug string) *helpRef {
	return func(slug string) *helpRef {
		a, ok := help.Get(lang, slug, true)
		if !ok {
			return nil
		}
		return &helpRef{a.Slug, a.Title}
	}
}

func (h helpHandlers) render(w http.ResponseWriter, v helpView) {
	v.AssetVersion = assetVersion
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := tmpl[i18n.Normalize(v.Lang)]["help"].ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render help: %v", err)
	}
}

func (h helpHandlers) index(w http.ResponseWriter, r *http.Request) {
	v := helpView{viewData: h.data(r, "help.title")}
	if v.Query = r.URL.Query().Get("q"); v.Query != "" {
		v.Hits = help.Search(v.Lang, v.Query, v.User.IsAdmin)
	} else {
		v.Sections = help.Sections(v.Lang, v.User.IsAdmin)
	}
	h.render(w, v)
}

func (h helpHandlers) article(w http.ResponseWriter, r *http.Request) {
	v := helpView{viewData: h.data(r, "help.title")}
	a, ok := help.Get(v.Lang, r.PathValue("slug"), v.User.IsAdmin)
	if !ok {
		http.NotFound(w, r)
		return
	}
	v.Title, v.Article = a.Title, &a
	for _, s := range help.Sections(v.Lang, v.User.IsAdmin) {
		if s.Key == a.Area {
			v.Sections = []help.Section{s}
		}
	}
	h.render(w, v)
}
