package api

import (
	"errors"
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/timelog"
)

func (a api) timeLogRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/hours", j(a.ownHours))
	mux.Handle("POST /api/v1/hours", j(a.addHours))
	mux.Handle("PATCH /api/v1/hours/{hid}", j(a.changeHours))
	mux.Handle("DELETE /api/v1/hours/{hid}", j(a.deleteHours))
	mux.Handle("POST /api/v1/hours/clock", j(a.startClock))
	mux.Handle("POST /api/v1/hours/clock/stop", j(a.stopClock))
	mux.Handle("DELETE /api/v1/hours/clock", j(a.discardClock))
	mux.Handle("GET /api/v1/pages/{id}/hours", j(a.boardHours))
}

func (a api) ownHours(r *http.Request, u auth.User) (int, any, error) {
	w, err := a.d.Hours.Week(r.Context(), u, r.URL.Query().Get("week"))
	return http.StatusOK, w.JSON(), err
}

func (a api) boardHours(r *http.Request, u auth.User) (int, any, error) {
	b, err := a.d.Hours.Board(r.Context(), u, r.PathValue("id"), r.URL.Query().Get("week"))
	return http.StatusOK, b.JSON(), err
}

func (a api) addHours(r *http.Request, u auth.User) (int, any, error) {
	var in timelog.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	x, err := a.d.Hours.AddFrom(r.Context(), u, in)
	return http.StatusCreated, x.JSON(), err
}

func (a api) changeHours(r *http.Request, u auth.User) (int, any, error) {
	var in timelog.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	x, err := a.d.Hours.ChangeFrom(r.Context(), u, r.PathValue("hid"), in)
	return http.StatusOK, x.JSON(), err
}

func (a api) deleteHours(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Hours.Delete(r.Context(), u, r.PathValue("hid"))
}

func (a api) startClock(r *http.Request, u auth.User) (int, any, error) {
	var in timelog.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	c, err := a.d.Hours.Start(r.Context(), u, in.PageID, in.CardID)
	return http.StatusOK, c.JSON(), err
}

func (a api) stopClock(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		ID string `json:"id"`
		timelog.Body
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	x, err := a.d.Hours.StopFrom(r.Context(), u, in.ID, in.Body)
	if before := (*timelog.StoppedError)(nil); errors.As(err, &before) {
		return http.StatusConflict, map[string]any{"error": i18n.Localize(err, reqLang(r)), "entry": before.Saved.JSON()}, nil
	}
	return http.StatusOK, x.JSON(), err
}

func (a api) discardClock(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Hours.Discard(r.Context(), u, r.URL.Query().Get("id"))
}
