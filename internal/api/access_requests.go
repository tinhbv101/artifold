package api

import (
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

const accessRoot = "access-requests"

type accessRequestJSON struct {
	ID        int64  `json:"id"`
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	Name      string `json:"name"`
	Email     string `json:"email"`
	Note      string `json:"note"`
	CreatedAt string `json:"created_at"`
}

func (a api) accessRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("POST /api/v1/access-requests", j(a.askAccess))
	mux.Handle("GET /api/v1/access-requests", j(a.listAccessRequests))
	mux.Handle("POST /api/v1/access-requests/{rid}/decide", j(a.decideAccess))
}

// askAccess answers 202 for any page id, whether or not the page exists and whatever became of the request.
func (a api) askAccess(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		PageID string `json:"page_id"`
		Note   string `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusAccepted, nil, a.d.Pages.AskAccess(r.Context(), u, in.PageID, in.Note)
}

func (a api) listAccessRequests(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Pages.AccessRequests(r.Context(), u, r.URL.Query().Get("page_id"))
	if err != nil {
		return 0, nil, err
	}
	out := make([]accessRequestJSON, 0, len(list))
	for _, q := range list {
		out = append(out, accessRequestJSON{q.ID, q.PageID, q.PageTitle, q.Name, q.Email, q.Note, ts(q.CreatedAt)})
	}
	return http.StatusOK, map[string]any{"requests": out}, nil
}

func (a api) decideAccess(r *http.Request, u auth.User) (int, any, error) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	var in struct{ Role string }
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	role, err := parseRole(in.Role, true)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.DecideAccess(r.Context(), u, id, role)
}
