package api

import (
	"errors"
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/dailyreport"
	"teampages/internal/i18n"
)

func (a api) dailyReportRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/daily-reports", j(a.listDailyReports))
	mux.Handle("POST /api/v1/daily-reports", j(a.createDailyReport))
	mux.Handle("GET /api/v1/daily-reports/{rid}", j(a.getDailyReport))
	mux.Handle("PATCH /api/v1/daily-reports/{rid}", j(a.updateDailyReport))
	mux.Handle("PUT /api/v1/daily-reports/{rid}/answer", j(a.answerDailyReport))
	mux.Handle("POST /api/v1/daily-reports/{rid}/stop", j(a.stopDailyReport))
	mux.Handle("POST /api/v1/daily-reports/{rid}/document", j(a.dailyReportDocument))
}

func (a api) dailyReport(r *http.Request, status int, d dailyreport.Report, err error) (int, any, error) {
	if errors.Is(err, dailyreport.ErrStale) {
		return http.StatusConflict, map[string]string{"error": i18n.T(reqLang(r), "daily.changed")}, nil
	}
	if err != nil {
		return 0, nil, err
	}
	return status, d.JSON(a.d.Cfg.AppOrigin), nil
}

func (a api) listDailyReports(r *http.Request, u auth.User) (int, any, error) {
	out, err := a.d.Reports.Listing(r.Context(), u, a.d.Cfg.AppOrigin)
	return http.StatusOK, out, err
}

func (a api) createDailyReport(r *http.Request, u auth.User) (int, any, error) {
	var in dailyreport.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	d, err := a.d.Reports.CreateFrom(r.Context(), u, in)
	return a.dailyReport(r, http.StatusCreated, d, err)
}

func (a api) getDailyReport(r *http.Request, u auth.User) (int, any, error) {
	d, err := a.d.Reports.Get(r.Context(), u, r.PathValue("rid"), r.FormValue("day"))
	return a.dailyReport(r, http.StatusOK, d, err)
}

func (a api) updateDailyReport(r *http.Request, u auth.User) (int, any, error) {
	var in dailyreport.Body
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	d, err := a.d.Reports.UpdateFrom(r.Context(), u, r.PathValue("rid"), in)
	return a.dailyReport(r, http.StatusOK, d, err)
}

func (a api) answerDailyReport(r *http.Request, u auth.User) (int, any, error) {
	var in dailyreport.AnswerBody
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	if err := a.d.Reports.Answer(r.Context(), u, r.PathValue("rid"), in.Day, in.Version, in.Answers); err != nil {
		return a.dailyReport(r, 0, dailyreport.Report{}, err)
	}
	return http.StatusNoContent, nil, nil
}

func (a api) stopDailyReport(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Reports.Stop(r.Context(), u, r.PathValue("rid"))
}

func (a api) dailyReportDocument(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Day  string `json:"day"`
		Week bool   `json:"week"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	id, err := a.d.Reports.Document(r.Context(), u, r.PathValue("rid"), in.Day, in.Week, reqLang(r))
	return http.StatusCreated, map[string]string{"id": id, "url": a.d.Cfg.AppOrigin + "/a/" + id}, err
}
