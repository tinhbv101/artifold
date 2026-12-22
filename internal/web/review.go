package web

import (
	"net/http"
	"slices"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/pageviews"
)

const topPagesShown = 10

func (h pageHandlers) requestReview(r *http.Request, u auth.User, id string) (string, error) {
	if err := r.ParseForm(); err != nil {
		return "", err
	}
	_, err := h.d.Pages.RequestReview(r.Context(), u, id, r.PostForm["reviewers"], r.PostFormValue("note"))
	return "/a/" + id + "#review", err
}

func (h pageHandlers) decideReview(r *http.Request, u auth.User, id string) (string, error) {
	_, err := h.d.Pages.DecideReview(r.Context(), u, id, r.PostFormValue("decision"), r.PostFormValue("note"))
	return "/a/" + id + "#review", err
}

// loadReview fills the review panel; reviewer candidates are loaded only for those who may request.
func (h pageHandlers) loadReview(r *http.Request, v *viewData) error {
	rv, err := h.d.Pages.ReviewOf(r.Context(), v.User, v.Page.ID)
	if err != nil {
		return err
	}
	v.Review = &rv
	if !rv.CanRequest {
		return nil
	}
	viewers, err := h.d.Pages.Viewers(r.Context(), v.Page.ID)
	if err != nil {
		return err
	}
	v.Reviewers = slices.DeleteFunc(viewers, func(x auth.User) bool { return x.ID == v.User.ID })
	return nil
}

func (h pageHandlers) recordView(r *http.Request, p pages.Page, uid int64) {
	if h.d.Views != nil && r.Method == http.MethodGet && p.DeletedAt == nil {
		h.d.Views.Signed(p.ID, uid)
	}
}

type statsView struct {
	pageviews.Stats
	Peak int
}

// pageStats shows the owner who viewed the page and daily counts; nobody else sees who viewed.
func (h pageHandlers) pageStats(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "common.views")
	p, err := h.d.Pages.Get(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if p.MyRole != pages.RoleOwner {
		h.fail(w, r, pages.ErrForbidden)
		return
	}
	s, err := h.d.Views.PageStats(r.Context(), p.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	sv := &statsView{Stats: s, Peak: 1}
	for _, d := range s.Days {
		sv.Peak = max(sv.Peak, d.Members+d.Public)
	}
	v.Page, v.Stats = p, sv
	w.Header().Set("Cache-Control", "no-store")
	render(w, "stats", "layout", http.StatusOK, v)
}
