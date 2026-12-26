package api

import (
	"errors"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live/form"
	"teampages/internal/pages"
)

func (a api) approvalRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/approvals", j(a.listApprovals))
	mux.Handle("GET /api/v1/approvals/{rid}", j(a.approvalAction(func(r *http.Request, u auth.User, id int64) (form.Request, error) {
		return a.d.Forms.Request(r.Context(), u, id)
	})))
	mux.Handle("POST /api/v1/approvals/{rid}/decide", j(a.approvalAction(a.decideApproval)))
	mux.Handle("POST /api/v1/approvals/{rid}/withdraw", j(a.approvalAction(func(r *http.Request, u auth.User, id int64) (form.Request, error) {
		return a.d.Forms.Withdraw(r.Context(), u, id)
	})))
}

func (a api) listApprovals(r *http.Request, u auth.User) (int, any, error) {
	waiting, err := a.d.Forms.Waiting(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	mine, err := a.d.Forms.Mine(r.Context(), u)
	return http.StatusOK, map[string]any{"waiting": waiting, "mine": mine}, err
}

func (a api) decideApproval(r *http.Request, u auth.User, id int64) (form.Request, error) {
	var in struct {
		Step     int    `json:"step"`
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return form.Request{}, err
	}
	return a.d.Forms.Decide(r.Context(), u, id, in.Step, in.Decision, in.Note)
}

// approvalAction answers with the request; one whose step was closed meanwhile answers 409 with its state now.
func (a api) approvalAction(fn func(*http.Request, auth.User, int64) (form.Request, error)) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
		if err != nil {
			return 0, nil, pages.ErrNotFound
		}
		req, err := fn(r, u, id)
		locked := errors.Is(err, form.ErrSheetLocked)
		if !locked && !errors.Is(err, form.ErrStepClosed) {
			return http.StatusOK, req, err
		}
		if req, err = a.d.Forms.Request(r.Context(), u, id); err != nil {
			return 0, nil, err
		}
		why := "approvals.step_closed"
		if locked {
			why = "approvals.sheet_locked"
		}
		return http.StatusConflict, map[string]any{"error": i18n.T(reqLang(r), why), "request": req}, nil
	}
}
