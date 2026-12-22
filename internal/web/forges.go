package web

import (
	"errors"
	"html/template"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/forges"
	"teampages/internal/pages"
)

var forgesTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/forges.html"))
})

type forgeView struct {
	viewData
	Tokens    []forges.Token
	Hooks     []forges.Hook
	Boards    []pages.Page
	NewURL    string
	NewSecret string
	Error     string
}

type forgeHandlers struct {
	pageHandlers
}

func (h forgeHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /settings/forges", read(h.settings))
	mux.Handle("POST /settings/forges/token", write(h.setToken))
	mux.Handle("POST /settings/forges/token/{provider}/delete", write(h.deleteToken))
	mux.Handle("POST /settings/forges/hooks", write(h.createHook))
	mux.Handle("POST /settings/forges/hooks/{hid}/resume", write(h.hookAction(true)))
	mux.Handle("POST /settings/forges/hooks/{hid}/delete", write(h.hookAction(false)))
	mux.HandleFunc("POST /hooks/forge/{token}", h.d.Forges.ServeHook)
}

func (h forgeHandlers) view(r *http.Request) (forgeView, error) {
	v := forgeView{viewData: h.data(r, "common.github_gitlab")}
	v.AssetVersion = assetVersion
	ctx, u := r.Context(), v.User
	var err error
	if v.Tokens, err = h.d.Forges.Tokens(ctx, u.ID); err != nil {
		return v, err
	}
	if v.Hooks, err = h.d.Forges.Hooks(ctx, u.ID); err != nil {
		return v, err
	}
	list, err := h.d.Pages.List(ctx, u, pages.ListFilter{Tab: pages.TabAll, Kind: "tasks"})
	v.Boards = slices.DeleteFunc(list, func(p pages.Page) bool { return p.MyRole < pages.RoleEdit })
	return v, err
}

func (h forgeHandlers) show(w http.ResponseWriter, r *http.Request, status int, fill func(*forgeView)) {
	v, err := h.view(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fill(&v)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := forgesTmpl.For(v.Lang).ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render forges: %v", err)
	}
}

func (h forgeHandlers) failForm(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, pages.ErrInvalid) {
		h.fail(w, r, err)
		return
	}
	h.show(w, r, http.StatusBadRequest, func(v *forgeView) {
		v.Error = strings.TrimPrefix(i18n.LocalizePage(err, v.Lang), pages.ErrInvalid.Error()+": ")
	})
}

func (h forgeHandlers) settings(w http.ResponseWriter, r *http.Request) {
	h.show(w, r, http.StatusOK, func(*forgeView) {})
}

func (h forgeHandlers) setToken(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Forges.SetToken(r.Context(), u.ID, r.PostFormValue("provider"), r.PostFormValue("token"), r.PostFormValue("base_url")); err != nil {
		h.failForm(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings/forges", http.StatusSeeOther)
}

func (h forgeHandlers) deleteToken(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Forges.DeleteToken(r.Context(), u.ID, r.PathValue("provider")); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings/forges", http.StatusSeeOther)
}

func (h forgeHandlers) createHook(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	_, tok, secret, err := h.d.Forges.CreateHook(r.Context(), u, pageRef(r.PostFormValue("page_id")), r.PostFormValue("column"))
	if err != nil {
		h.failForm(w, r, err)
		return
	}
	h.show(w, r, http.StatusOK, func(v *forgeView) { v.NewURL, v.NewSecret = h.d.Forges.HookURL(tok), secret })
}

func (h forgeHandlers) hookAction(resume bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		id, err := strconv.ParseInt(r.PathValue("hid"), 10, 64)
		switch {
		case err != nil:
			err = pages.ErrNotFound
		case resume:
			err = h.d.Forges.ResumeHook(r.Context(), u, id)
		default:
			err = h.d.Forges.DeleteHook(r.Context(), u.ID, id)
		}
		if err != nil {
			h.failForm(w, r, err)
			return
		}
		http.Redirect(w, r, "/settings/forges", http.StatusSeeOther)
	}
}
