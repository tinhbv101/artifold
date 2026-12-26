package api

import (
	"net/http"

	"teampages/internal/auth"
)

func (a api) myWork(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	session, _ := auth.SessionTokenFrom(r.Context())
	out, err := a.d.Agenda.Work(r.Context(), u, q.Get("kind"), q.Get("timezone"), a.d.Cfg.AppOrigin, session == "")
	return http.StatusOK, out, err
}
