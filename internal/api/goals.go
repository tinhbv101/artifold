package api

import (
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/goals"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

func (a api) goalRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/goals", j(a.listGoals))
	mux.Handle("POST /api/v1/goals", j(a.addGoal))
	mux.Handle("PUT /api/v1/goals/reminder", j(a.remindOfGoals))
	mux.Handle("GET /api/v1/goals/{gid}", j(a.getGoal))
	mux.Handle("PATCH /api/v1/goals/{gid}", j(a.setGoal))
	mux.Handle("DELETE /api/v1/goals/{gid}", j(a.deleteGoal))
	mux.Handle("POST /api/v1/goals/{gid}/reopen", j(a.reopenGoal))
	mux.Handle("POST /api/v1/goals/{gid}/checkins", j(a.checkInGoal))
	mux.Handle("POST /api/v1/goals/{gid}/results", j(a.addGoalResult))
	mux.Handle("PATCH /api/v1/goals/{gid}/results/{kid}", j(a.setGoalResult))
	mux.Handle("DELETE /api/v1/goals/{gid}/results/{kid}", j(a.deleteGoalResult))
	mux.Handle("PUT /api/v1/goals/{gid}/results/{kid}/source", j(a.bindGoalResult))
	mux.Handle("DELETE /api/v1/goals/{gid}/results/{kid}/source", j(a.unbindGoalResult))
}

func (a api) goalOut(status int, g goals.Goal, err error) (int, any, error) {
	return status, g.JSON(a.d.Cfg.AppOrigin), err
}

func (a api) listGoals(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	in := goals.Query{Quarter: q.Get("quarter"), Mine: q.Get("mine") == "1"}
	if v := q.Get("workspace_id"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil || id < 0 {
			return 0, nil, i18n.Wrap(pages.ErrInvalid, "workspace_id phải là số")
		}
		in.Workspace, in.Team = id, id == 0
	}
	out, err := a.d.Goals.Listing(r.Context(), u, a.d.Cfg.AppOrigin, in)
	return http.StatusOK, out, err
}

func (a api) addGoal(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		goals.Body
		Quarter string             `json:"quarter"`
		Results []goals.ResultBody `json:"results"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	g, err := a.d.Goals.CreateFrom(r.Context(), u, in.Quarter, in.Body, in.Results)
	return a.goalOut(http.StatusCreated, g, err)
}

func (a api) getGoal(r *http.Request, u auth.User) (int, any, error) {
	g, err := a.d.Goals.Get(r.Context(), u, r.PathValue("gid"))
	return a.goalOut(http.StatusOK, g, err)
}

func (a api) setGoal(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		goals.Body
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	g, err := a.d.Goals.UpdateFrom(r.Context(), u, r.PathValue("gid"), in.Body, in.Confirm)
	return a.goalOut(http.StatusOK, g, err)
}

func (a api) deleteGoal(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Goals.Delete(r.Context(), u, r.PathValue("gid"))
}

func (a api) reopenGoal(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	g, err := a.d.Goals.Reopen(r.Context(), u, r.PathValue("gid"), in.Confirm)
	return a.goalOut(http.StatusOK, g, err)
}

func (a api) checkInGoal(r *http.Request, u auth.User) (int, any, error) {
	var in struct{ Status, Note string }
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	g, err := a.d.Goals.CheckIn(r.Context(), u, r.PathValue("gid"), in.Status, in.Note)
	return a.goalOut(http.StatusCreated, g, err)
}

func (a api) addGoalResult(r *http.Request, u auth.User) (int, any, error) {
	var in goals.ResultBody
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	g, err := a.d.Goals.AddResultFrom(r.Context(), u, r.PathValue("gid"), in)
	return a.goalOut(http.StatusCreated, g, err)
}

func (a api) setGoalResult(r *http.Request, u auth.User) (int, any, error) {
	var in goals.ResultBody
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	g, err := a.d.Goals.SetResultFrom(r.Context(), u, r.PathValue("gid"), r.PathValue("kid"), in)
	return a.goalOut(http.StatusOK, g, err)
}

func (a api) deleteGoalResult(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Goals.DeleteResult(r.Context(), u, r.PathValue("gid"), r.PathValue("kid"))
}

func (a api) bindGoalResult(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		goals.Source
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	g, err := a.d.Goals.Bind(r.Context(), u, r.PathValue("gid"), r.PathValue("kid"), in.Source, in.Confirm)
	return a.goalOut(http.StatusOK, g, err)
}

func (a api) unbindGoalResult(r *http.Request, u auth.User) (int, any, error) {
	g, err := a.d.Goals.Unbind(r.Context(), u, r.PathValue("gid"), r.PathValue("kid"))
	return a.goalOut(http.StatusOK, g, err)
}

func (a api) remindOfGoals(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		On *bool `json:"on"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	if in.On == nil {
		return 0, nil, i18n.Wrap(pages.ErrInvalid, "on phải là true hoặc false")
	}
	return http.StatusNoContent, nil, a.d.Goals.SetReminder(r.Context(), u, *in.On)
}
