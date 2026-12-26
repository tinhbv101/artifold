package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

func (a api) quickActionRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("POST /api/v1/pages/{id}/review/rounds/{round}/decide", j(a.decideReviewRound))
	mux.Handle("POST /api/v1/pages/{id}/tasks/cards/{card}/done", j(a.markCardDone))
}

func (a api) decideReviewRound(r *http.Request, u auth.User) (int, any, error) {
	round, err := strconv.Atoi(r.PathValue("round"))
	if err != nil || round < 1 {
		return 0, nil, fmt.Errorf("%w: bad review round", pages.ErrInvalid)
	}
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	rv, err := a.d.Pages.DecideReviewRound(r.Context(), u, r.PathValue("id"), round, in.Decision, in.Note)
	if errors.Is(err, pages.ErrStaleRound) {
		return http.StatusConflict, map[string]string{"error": err.Error()}, nil
	}
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, toReviewJSON(rv), nil
}

func (a api) markCardDone(r *http.Request, u auth.User) (int, any, error) {
	card := r.PathValue("card")
	_, err := a.d.Live.Update(r.Context(), u.ID, r.PathValue("id"), tasks.Kind.Name, 1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		ops, _, _, err := tasks.DoneOps(tasks.Load(recs), card)
		return ops, err
	})
	switch {
	case errors.Is(err, tasks.ErrNoDoneColumn):
		return http.StatusConflict, map[string]string{"error": err.Error()}, nil
	case errors.Is(err, live.ErrNotLive):
		return 0, nil, pages.ErrNotFound
	case errors.Is(err, live.ErrRate):
		return http.StatusTooManyRequests, map[string]string{"error": "too many requests, try again"}, nil
	case err != nil:
		return 0, nil, err
	}
	return http.StatusNoContent, nil, nil
}
