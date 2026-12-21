package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

var errNoDoneColumn = errors.New("the board has no done column")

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
		return doneOps(tasks.Load(recs), card)
	})
	switch {
	case errors.Is(err, errNoDoneColumn):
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

func doneOps(b *tasks.Board, cardID string) ([]live.Op, error) {
	var target *tasks.Column
	inDone, found := false, false
	cols := b.Columns()
	for i, col := range cols {
		if target == nil && col.IsDone() {
			target = &cols[i]
		}
		if slices.ContainsFunc(b.Cards(col.ID), func(c tasks.Card) bool { return c.ID == cardID }) {
			found, inDone = true, col.IsDone()
		}
	}
	switch {
	case !found:
		return nil, pages.ErrNotFound
	case target == nil:
		return nil, errNoDoneColumn
	case inDone:
		return nil, nil
	}
	last := ""
	if cards := b.Cards(target.ID); len(cards) > 0 {
		last = cards[len(cards)-1].At
	}
	at, err := sheet.KeyBetween(last, "")
	if err != nil {
		return nil, err
	}
	column, _ := json.Marshal(target.ID)
	pos, _ := json.Marshal(at)
	return []live.Op{{Op: "patch", Coll: "cards", ID: cardID, Fields: map[string]json.RawMessage{"column": column, "at": pos}}}, nil
}
