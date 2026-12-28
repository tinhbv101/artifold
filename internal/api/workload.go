package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/workload"
)

type workloadWeekJSON struct {
	Week    string   `json:"week"`
	Hours   float64  `json:"hours"`
	Overdue float64  `json:"overdue"`
	Over    float64  `json:"over"`
	Limit   *float64 `json:"limit,omitempty"`
	Logged  float64  `json:"logged,omitempty"`
}

type workloadPersonJSON struct {
	ID          int64              `json:"id"`
	Name        string             `json:"name"`
	State       string             `json:"state"`
	WeeklyHours *float64           `json:"weekly_hours"`
	Weeks       []workloadWeekJSON `json:"weeks"`
}

type workloadCardJSON struct {
	PageID    string   `json:"page_id"`
	PageTitle string   `json:"page_title"`
	CardID    string   `json:"card_id"`
	Title     string   `json:"title"`
	Missing   []string `json:"missing"`
}

type workloadJSON struct {
	Weeks         []string             `json:"weeks"`
	CurrentWeek   string               `json:"current_week"`
	People        []workloadPersonJSON `json:"people"`
	Unplanned     []workloadCardJSON   `json:"unplanned"`
	UnplannedMore int                  `json:"unplanned_more"`
	Partial       bool                 `json:"partial"`
}

func (a api) workloadRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/workload", j(a.workload))
}

func (a api) workload(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	v, err := a.d.Workload.View(r.Context(), u, workload.Query{From: q.Get("from"), Board: q.Get("board"), Person: q.Get("person")})
	if err != nil {
		return 0, nil, err
	}
	out := workloadJSON{Weeks: v.Weeks, CurrentWeek: v.Current, People: []workloadPersonJSON{}, Unplanned: []workloadCardJSON{}, UnplannedMore: v.UnplannedMore, Partial: v.Partial}
	for _, p := range v.Rows {
		x := workloadPersonJSON{ID: p.ID, Name: p.Name, State: p.State}
		if p.HasLimit {
			h := p.Limit.Float()
			x.WeeklyHours = &h
		}
		for _, c := range p.Cells {
			var limit *float64
			if c.Limit != p.Limit {
				h := c.Limit.Float()
				limit = &h
			}
			x.Weeks = append(x.Weeks, workloadWeekJSON{c.Week, c.Hours.Float(), c.Overdue.Float(), c.Over.Float(), limit, c.Logged.Float()})
		}
		out.People = append(out.People, x)
	}
	for _, c := range v.Unplanned {
		x := workloadCardJSON{PageID: c.Page, PageTitle: c.Board, CardID: c.ID, Title: c.Title}
		if c.NoDue {
			x.Missing = append(x.Missing, "due")
		}
		if c.NoEstimate {
			x.Missing = append(x.Missing, "estimate")
		}
		out.Unplanned = append(out.Unplanned, x)
	}
	return http.StatusOK, out, nil
}
