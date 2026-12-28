package api

import (
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/timeoff"
)

func (a api) timeOffRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/time-off", j(a.listTimeOff))
	mux.Handle("POST /api/v1/time-off", j(a.addTimeOff))
	mux.Handle("PATCH /api/v1/time-off/{oid}", j(a.setTimeOff))
	mux.Handle("DELETE /api/v1/time-off/{oid}", j(a.deleteTimeOff))
	mux.Handle("POST /api/v1/holidays", j(a.addHoliday))
	mux.Handle("DELETE /api/v1/holidays/{oid}", j(a.deleteHoliday))
}

func timeOffID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("oid"), 10, 64)
	if err != nil || id <= 0 {
		return 0, pages.ErrNotFound
	}
	return id, nil
}

func (a api) listTimeOff(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	out, err := a.d.TimeOff.Listing(r.Context(), u, q.Get("from"), q.Get("to"), q.Get("person"))
	return http.StatusOK, out, err
}

func (a api) saveTimeOff(r *http.Request, u auth.User, status int, id int64) (int, any, error) {
	var in timeoff.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	e, err := a.d.TimeOff.SaveFrom(r.Context(), u, id, in)
	return status, e.JSON(), err
}

func (a api) addTimeOff(r *http.Request, u auth.User) (int, any, error) {
	return a.saveTimeOff(r, u, http.StatusCreated, 0)
}

func (a api) setTimeOff(r *http.Request, u auth.User) (int, any, error) {
	id, err := timeOffID(r)
	if err != nil {
		return 0, nil, err
	}
	return a.saveTimeOff(r, u, http.StatusOK, id)
}

func (a api) deleteTimeOff(r *http.Request, u auth.User) (int, any, error) {
	id, err := timeOffID(r)
	if err == nil {
		err = a.d.TimeOff.Delete(r.Context(), u, id)
	}
	return http.StatusNoContent, nil, err
}

func (a api) addHoliday(r *http.Request, u auth.User) (int, any, error) {
	var in timeoff.HolidayJSON
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.TimeOff.AddHoliday(r.Context(), u, timeoff.Holiday{From: in.From, To: in.To, Name: in.Name})
}

func (a api) deleteHoliday(r *http.Request, u auth.User) (int, any, error) {
	id, err := timeOffID(r)
	if err == nil {
		err = a.d.TimeOff.DeleteHoliday(r.Context(), u, id)
	}
	return http.StatusNoContent, nil, err
}
