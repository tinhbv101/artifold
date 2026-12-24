package api

import (
	"net/http"
	"time"

	"teampages/internal/auth"
)

const readRoot = "read-requests"

type readRequestJSON struct {
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	Round     int    `json:"round"`
	Asker     string `json:"asker"`
	Due       string `json:"due,omitempty"`
	CreatedAt string `json:"created_at"`
	ChangedAt string `json:"changed_at,omitempty"`
}

func (a api) readRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/read-requests", j(a.listReadRequests))
	mux.Handle("POST /api/v1/read-requests/{id}/confirm", j(a.confirmReading))
}

func optionalTS(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return ts(t)
}

func (a api) listReadRequests(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Pages.ToRead(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	out := make([]readRequestJSON, 0, len(list))
	for _, q := range list {
		out = append(out, readRequestJSON{q.PageID, q.PageTitle, q.Number, q.Asker, q.Due, ts(q.CreatedAt), optionalTS(q.ChangedAt)})
	}
	return http.StatusOK, map[string]any{"requests": out}, nil
}

func (a api) confirmReading(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Round int `json:"round"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.ConfirmRead(r.Context(), u, r.PathValue("id"), in.Round)
}
