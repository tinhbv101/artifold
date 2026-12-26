package web

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type lockHandlers struct{ pageHandlers }

func (h lockHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /a/{id}/lock", read(h.state))
	mux.Handle("POST /a/{id}/lock", write(h.action(h.lock)))
	mux.Handle("POST /a/{id}/unlock", write(h.action(h.unlock)))
	mux.Handle("POST /a/{id}/editors-lock", write(h.action(h.editorsLock)))
}

func (h lockHandlers) state(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	var err error
	if v.Page, err = h.d.Pages.Get(r.Context(), v.User, r.PathValue("id")); err != nil {
		h.fail(w, r, err)
		return
	}
	v.IsOwner = v.Page.MyRole == pages.RoleOwner
	render(w, "view", "lock-state", http.StatusOK, v)
}

func (h lockHandlers) lock(r *http.Request, u auth.User, id string) (string, error) {
	return "/a/" + id, h.d.Pages.Lock(r.Context(), u, id)
}

func (h lockHandlers) unlock(r *http.Request, u auth.User, id string) (string, error) {
	return "/a/" + id, h.d.Pages.Unlock(r.Context(), u, id)
}

func (h lockHandlers) editorsLock(r *http.Request, u auth.User, id string) (string, error) {
	return "/a/" + id, h.d.Pages.SetEditorsLock(r.Context(), u, id, r.PostFormValue("on") == "1")
}
