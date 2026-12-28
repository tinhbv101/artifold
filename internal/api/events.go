package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/teamevents"
)

func (a api) eventRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/events", j(a.listEvents))
	mux.Handle("POST /api/v1/events", j(a.addEvent))
	mux.Handle("GET /api/v1/events/{eid}", j(a.getEvent))
	mux.Handle("PATCH /api/v1/events/{eid}", j(a.setEvent))
	mux.Handle("DELETE /api/v1/events/{eid}", j(a.cancelEvent))
	mux.Handle("PUT /api/v1/events/{eid}/answer", j(a.answerEvent))
}

func (a api) event(status int, e teamevents.Event, err error) (int, any, error) {
	if err != nil {
		return 0, nil, err
	}
	return status, e.JSON(a.d.Cfg.AppOrigin), nil
}

func (a api) listEvents(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	out, err := a.d.Events.Listing(r.Context(), u, q.Get("timezone"), a.d.Cfg.AppOrigin,
		teamevents.Query{From: q.Get("from"), To: q.Get("to"), Page: q.Get("page_id"), Mine: q.Get("mine") == "true"})
	return http.StatusOK, out, err
}

func (a api) getEvent(r *http.Request, u auth.User) (int, any, error) {
	e, err := a.d.Events.Get(r.Context(), u, r.PathValue("eid"), r.URL.Query().Get("day"))
	return a.event(http.StatusOK, e, err)
}

func (a api) addEvent(r *http.Request, u auth.User) (int, any, error) {
	var in teamevents.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	e, err := a.d.Events.CreateFrom(r.Context(), u, in)
	return a.event(http.StatusCreated, e, err)
}

func (a api) setEvent(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		teamevents.Body
		Day   string `json:"day"`
		Scope string `json:"scope"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	e, err := a.d.Events.UpdateFrom(r.Context(), u, r.PathValue("eid"), in.Day, in.Scope, in.Body)
	return a.event(http.StatusOK, e, err)
}

func (a api) cancelEvent(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	return http.StatusNoContent, nil, a.d.Events.Cancel(r.Context(), u, r.PathValue("eid"), q.Get("day"), q.Get("scope"), nil)
}

func (a api) answerEvent(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Answer string `json:"answer"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Events.Answer(r.Context(), u, r.PathValue("eid"), in.Answer)
}
