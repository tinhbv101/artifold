package api

import (
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/pages"
)

func (a api) automationRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/automations", j(a.listAutomations))
	mux.Handle("POST /api/v1/automations", j(a.createAutomation))
	mux.Handle("GET /api/v1/automations/{rid}", j(a.ruleAction(func(r *http.Request, u auth.User, id int64) (int, any, error) {
		rule, err := a.d.Automations.Get(r.Context(), u.ID, id)
		return http.StatusOK, rule, err
	})))
	mux.Handle("PUT /api/v1/automations/{rid}", j(a.ruleAction(func(r *http.Request, u auth.User, id int64) (int, any, error) {
		var body automations.Rule
		if err := readJSON(r, &body); err != nil {
			return 0, nil, err
		}
		rule, err := a.d.Automations.Update(r.Context(), u, id, body)
		return http.StatusOK, rule, err
	})))
	mux.Handle("DELETE /api/v1/automations/{rid}", j(a.ruleAction(func(r *http.Request, u auth.User, id int64) (int, any, error) {
		return http.StatusNoContent, nil, a.d.Automations.Delete(r.Context(), u.ID, id)
	})))
	mux.Handle("POST /api/v1/automations/{rid}/enable", j(a.ruleAction(a.setRuleEnabled(true))))
	mux.Handle("POST /api/v1/automations/{rid}/disable", j(a.ruleAction(a.setRuleEnabled(false))))
	mux.Handle("GET /api/v1/automations/{rid}/runs", j(a.ruleAction(func(r *http.Request, u auth.User, id int64) (int, any, error) {
		runs, err := a.d.Automations.Runs(r.Context(), u.ID, id)
		return http.StatusOK, map[string]any{"runs": runs}, err
	})))
}

func (a api) setRuleEnabled(on bool) func(*http.Request, auth.User, int64) (int, any, error) {
	return func(r *http.Request, u auth.User, id int64) (int, any, error) {
		return http.StatusNoContent, nil, a.d.Automations.SetEnabled(r.Context(), u, id, on)
	}
}

func (a api) ruleAction(fn func(*http.Request, auth.User, int64) (int, any, error)) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
		if err != nil {
			return 0, nil, pages.ErrNotFound
		}
		return fn(r, u, id)
	}
}

func (a api) listAutomations(r *http.Request, u auth.User) (int, any, error) {
	rules, err := a.d.Automations.List(r.Context(), u.ID)
	return http.StatusOK, map[string]any{"rules": rules, "triggers": automations.Triggers, "actions": automations.Actions, "fields": automations.Fields}, err
}

func (a api) createAutomation(r *http.Request, u auth.User) (int, any, error) {
	var body automations.Rule
	if err := readJSON(r, &body); err != nil {
		return 0, nil, err
	}
	rule, err := a.d.Automations.Create(r.Context(), u, body)
	return http.StatusCreated, rule, err
}
