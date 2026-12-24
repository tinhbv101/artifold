package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

type askAccessView struct {
	ID   string
	Sent bool
}

type accessHandlers struct{ pageHandlers }

func (h accessHandlers) routes(mux *http.ServeMux, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("POST /a/{id}/access-requests", write(h.action(h.ask)))
	mux.Handle("POST /a/{id}/access-requests/{rid}", write(h.decide))
}

// failView is fail for the page screen: a member who gets "not found" for the page itself may ask for access, and the
// answer is the same whether or not the page exists.
func (h pageHandlers) failView(w http.ResponseWriter, r *http.Request, u auth.User, err error) {
	id := r.PathValue("id")
	if !errors.Is(err, pages.ErrNotFound) || u.External || r.Header.Get("HX-Request") == "true" || r.Header.Get("X-Requested-With") == "fetch" {
		h.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("v") != "" {
		if _, pageErr := h.d.Pages.Get(r.Context(), u, id); !errors.Is(pageErr, pages.ErrNotFound) {
			h.fail(w, r, err)
			return
		}
	}
	v := h.data(r, "title.error")
	v.Status, v.Msg = http.StatusNotFound, i18n.T(v.Lang, "error.page_not_found")
	v.AskAccess = &askAccessView{ID: id, Sent: r.URL.Query().Get("asked") == "1"}
	render(w, "error", "layout", v.Status, v)
}

func (h accessHandlers) ask(r *http.Request, u auth.User, id string) (string, error) {
	return "/a/" + url.PathEscape(id) + "?asked=1", h.d.Pages.AskAccess(r.Context(), u, id, r.PostFormValue("note"))
}

func (h accessHandlers) decide(w http.ResponseWriter, r *http.Request) {
	do := func(r *http.Request, u auth.User, _ string) error {
		id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
		if err != nil {
			return pages.ErrNotFound
		}
		role, err := postedRole(r)
		if err != nil {
			return err
		}
		return h.d.Pages.DecideAccess(r.Context(), u, id, role)
	}
	if r.Header.Get("HX-Request") == "true" {
		h.shareAction(do)(w, r)
		return
	}
	h.action(func(r *http.Request, u auth.User, id string) (string, error) { return "/activity", do(r, u, id) })(w, r)
}
