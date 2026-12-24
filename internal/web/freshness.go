package web

import (
	"net/http"
	"strconv"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type freshnessHandlers struct{ pageHandlers }

func (h freshnessHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /broken-links", read(h.brokenLinks))
	mux.Handle("GET /a/{id}/freshness/edit", read(h.dialog))
	mux.Handle("POST /a/{id}/freshness", write(h.action(h.set)))
	mux.Handle("POST /a/{id}/freshness/confirm", write(h.action(h.confirm)))
	mux.Handle("POST /a/{id}/freshness/clear", write(h.action(h.clear)))
}

func (h pageHandlers) loadFreshness(r *http.Request, v *viewData) error {
	if v.Page.DeletedAt != nil {
		return nil
	}
	f, err := h.d.Pages.FreshnessOf(r.Context(), v.User, v.Page.ID)
	v.Freshness = &f
	return err
}

func (h freshnessHandlers) dialog(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	var err error
	if v.Page, err = h.d.Pages.Get(r.Context(), v.User, r.PathValue("id")); err == nil {
		v.Readers, err = h.d.Pages.FreshnessPeople(r.Context(), v.User, v.Page.ID)
	}
	if err == nil {
		err = h.loadFreshness(r, &v)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Months, v.Today = pages.FreshnessMonths, time.Now().Format(dateLayout)
	render(w, "freshness", "freshness-dialog", http.StatusOK, v)
}

func (h freshnessHandlers) set(r *http.Request, u auth.User, id string) (string, error) {
	plan := pages.FreshnessPlan{Person: r.PostFormValue("person")}
	if every := r.PostFormValue("every"); every == "day" {
		plan.Day = r.PostFormValue("day")
	} else {
		n, err := strconv.Atoi(every)
		if err != nil {
			return "", pages.ErrInvalid
		}
		plan.Months = n
	}
	return freshnessPath(id), h.d.Pages.SetFreshness(r.Context(), u, id, plan)
}

func (h freshnessHandlers) confirm(r *http.Request, u auth.User, id string) (string, error) {
	return freshnessPath(id), h.d.Pages.ConfirmFreshness(r.Context(), u, id)
}

func (h freshnessHandlers) clear(r *http.Request, u auth.User, id string) (string, error) {
	return "/a/" + id, h.d.Pages.ClearFreshness(r.Context(), u, id)
}

func freshnessPath(id string) string { return "/a/" + id + "#freshness" }

func (h freshnessHandlers) brokenLinks(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "broken.title")
	if v.User.External {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	b, err := h.d.Pages.BrokenLinks(r.Context(), v.User)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.BrokenLinks = &b
	render(w, "broken-links", "layout", http.StatusOK, v)
}
