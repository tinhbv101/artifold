package api

import (
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
)

func (a api) decisions(r *http.Request, u auth.User) (int, any, error) {
	v := r.URL.Query()
	q := doc.DecisionQuery{Viewer: u.ID, Words: v.Get("q"), Status: v.Get("status"), Page: v.Get("page_id")}
	for name, into := range map[string]func(int64){"decided_by": func(n int64) { q.Who = n }, "limit": func(n int64) { q.Limit = int(min(n, doc.MaxDecisions)) }} {
		if v.Get(name) == "" {
			continue
		}
		n, err := strconv.ParseInt(v.Get(name), 10, 64)
		if err != nil || n < 1 {
			return 0, nil, pages.ErrInvalid
		}
		into(n)
	}
	out, err := a.d.Decisions.Listed(r.Context(), q, a.d.Cfg.AppOrigin)
	return http.StatusOK, out, err
}
