package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type reviewerJSON struct {
	Email     string  `json:"email"`
	Name      string  `json:"name"`
	Decision  string  `json:"decision"`
	Note      string  `json:"note"`
	DecidedAt *string `json:"decided_at"`
}

type reviewRoundJSON struct {
	Round     int            `json:"round"`
	Requester personJSON     `json:"requester"`
	Note      string         `json:"note"`
	Status    string         `json:"status"`
	CreatedAt string         `json:"created_at"`
	Reviewers []reviewerJSON `json:"reviewers"`
}

type reviewJSON struct {
	Status     string            `json:"status"`
	CanRequest bool              `json:"can_request"`
	CanDecide  bool              `json:"can_decide"`
	Rounds     []reviewRoundJSON `json:"rounds"`
}

func toReviewJSON(r pages.Review) reviewJSON {
	out := reviewJSON{Status: r.Status, CanRequest: r.CanRequest, CanDecide: r.CanDecide, Rounds: []reviewRoundJSON{}}
	for _, rd := range r.Rounds {
		j := reviewRoundJSON{Round: rd.Round, Requester: personJSON{rd.RequesterEmail, rd.RequesterName}, Note: rd.Note,
			Status: rd.Status, CreatedAt: ts(rd.CreatedAt), Reviewers: []reviewerJSON{}}
		for _, v := range rd.Reviewers {
			j.Reviewers = append(j.Reviewers, reviewerJSON{v.Email, v.Name, v.Decision, v.Note, optTS(v.DecidedAt)})
		}
		out.Rounds = append(out.Rounds, j)
	}
	return out
}

func (a api) reviewStatus(r *http.Request, u auth.User) (int, any, error) {
	rv, err := a.d.Pages.ReviewOf(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, toReviewJSON(rv), nil
}

func (a api) requestReview(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Reviewers []string `json:"reviewers"`
		Note      string   `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	rv, err := a.d.Pages.RequestReview(r.Context(), u, r.PathValue("id"), in.Reviewers, in.Note)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, toReviewJSON(rv), nil
}

func (a api) decideReview(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Decision string `json:"decision"`
		Note     string `json:"note"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	rv, err := a.d.Pages.DecideReview(r.Context(), u, r.PathValue("id"), in.Decision, in.Note)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, toReviewJSON(rv), nil
}
