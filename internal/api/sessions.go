package api

import (
	"errors"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type sessionJSON struct {
	ID         int64   `json:"id"`
	App        bool    `json:"app"`
	Browser    string  `json:"browser"`
	System     string  `json:"system"`
	Method     string  `json:"method"`
	Network    string  `json:"network"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	Current    bool    `json:"current"`
}

func (a api) sessionRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/sessions", j(a.listSessions))
	mux.Handle("DELETE /api/v1/sessions", j(a.endOtherSessions))
	mux.Handle("DELETE /api/v1/sessions/{id}", j(a.endSession))
}

func sessionError(err error) error {
	switch {
	case errors.Is(err, auth.ErrNoDevice):
		return pages.ErrNotFound
	case errors.Is(err, auth.ErrNotAllowed):
		return pages.ErrForbidden
	}
	return err
}

func (a api) listSessions(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Auth.Sessions(r.Context(), u)
	if err != nil {
		return 0, nil, sessionError(err)
	}
	out := make([]sessionJSON, 0, len(list))
	for _, s := range list {
		x := sessionJSON{ID: s.ID, App: s.Client == auth.ClientApp, Browser: s.Client, System: s.System, Method: s.Method, Network: s.Network,
			CreatedAt: ts(s.CreatedAt), LastUsedAt: optTS(s.LastUsedAt), Current: s.Current}
		if x.App {
			x.Browser = ""
		}
		out = append(out, x)
	}
	return http.StatusOK, map[string]any{"sessions": out}, nil
}

func (a api) endSession(r *http.Request, u auth.User) (int, any, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	return http.StatusNoContent, nil, sessionError(a.d.Auth.EndSession(r.Context(), u, id))
}

func (a api) endOtherSessions(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, sessionError(a.d.Auth.EndOtherSessions(r.Context(), u))
}
