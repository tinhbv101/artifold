package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/timechoice"
)

func (a api) timeChoiceRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/time-choices", j(a.listTimeChoices))
	mux.Handle("POST /api/v1/time-choices", j(a.askTimes))
	mux.Handle("GET /api/v1/time-choices/{qid}", j(a.getTimeChoice))
	mux.Handle("PUT /api/v1/time-choices/{qid}/answer", j(a.answerTimes))
	mux.Handle("POST /api/v1/time-choices/{qid}/decide", j(a.decideTime))
	mux.Handle("POST /api/v1/time-choices/{qid}/close", j(a.closeTimes))
}

func (a api) timeChoice(status int, c timechoice.Choice, err error) (int, any, error) {
	if err != nil {
		return 0, nil, err
	}
	return status, c.JSON(a.d.Cfg.AppOrigin), nil
}

func (a api) listTimeChoices(r *http.Request, u auth.User) (int, any, error) {
	out, err := a.d.Times.Listing(r.Context(), u, a.d.Cfg.AppOrigin)
	return http.StatusOK, out, err
}

func (a api) askTimes(r *http.Request, u auth.User) (int, any, error) {
	var in timechoice.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	c, err := a.d.Times.AskFrom(r.Context(), u, in)
	return a.timeChoice(http.StatusCreated, c, err)
}

func (a api) getTimeChoice(r *http.Request, u auth.User) (int, any, error) {
	c, err := a.d.Times.Get(r.Context(), u, r.PathValue("qid"))
	return a.timeChoice(http.StatusOK, c, err)
}

func (a api) answerTimes(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Answers []timechoice.Answer `json:"answers"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Times.Answer(r.Context(), u, r.PathValue("qid"), in.Answers)
}

func (a api) decideTime(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Slot int `json:"slot"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	c, err := a.d.Times.Decide(r.Context(), u, r.PathValue("qid"), in.Slot)
	return a.timeChoice(http.StatusOK, c, err)
}

func (a api) closeTimes(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Times.Close(r.Context(), u, r.PathValue("qid"))
}
