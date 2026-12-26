package api

import (
	"net/http"

	"teampages/internal/auth"
)

func (a api) lockRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("PUT /api/v1/pages/{id}/lock", j(a.lockPage(true)))
	mux.Handle("DELETE /api/v1/pages/{id}/lock", j(a.lockPage(false)))
	mux.Handle("PUT /api/v1/pages/{id}/editors-lock", j(a.setEditorsLock))
}

func (a api) lockPage(on bool) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		set := a.d.Pages.Unlock
		if on {
			set = a.d.Pages.Lock
		}
		return a.pageAfter(r, u, set(r.Context(), u, r.PathValue("id")))
	}
}

func (a api) setEditorsLock(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		On bool `json:"on"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return a.pageAfter(r, u, a.d.Pages.SetEditorsLock(r.Context(), u, r.PathValue("id"), in.On))
}

func (a api) pageAfter(r *http.Request, u auth.User, err error) (int, any, error) {
	if err != nil {
		return 0, nil, err
	}
	p, err := a.d.Pages.Get(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, a.pageJSON(r, p), nil
}
