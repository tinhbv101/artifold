package api

import (
	"errors"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live/form"
	"teampages/internal/pages"
)

func (a api) quizRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/pages/{id}/quiz", j(a.quiz))
	mux.Handle("PUT /api/v1/pages/{id}/quiz", j(quizChange(a.saveQuiz)))
	mux.Handle("POST /api/v1/pages/{id}/quiz/remark", j(quizChange(a.remarkQuiz)))
	mux.Handle("GET /api/v1/pages/{id}/quiz/papers", j(a.quizPapers))
	mux.Handle("PUT /api/v1/pages/{id}/quiz/papers/{rid}", j(quizChange(a.markQuiz)))
	mux.Handle("GET /api/v1/pages/{id}/quiz/mine", j(a.ownQuiz))
}

func quizChange(do handler) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		code, out, err := do(r, u)
		if errors.Is(err, form.ErrQuizChanged) {
			return http.StatusConflict, map[string]string{"error": i18n.LocalizeText(err.Error(), reqLang(r))}, nil
		}
		return code, out, err
	}
}

func (a api) quiz(r *http.Request, u auth.User) (int, any, error) {
	st, err := a.d.Forms.Quiz(r.Context(), u, r.PathValue("id"))
	return http.StatusOK, st, err
}

func (a api) saveQuiz(r *http.Request, u auth.User) (int, any, error) {
	var in form.Quiz
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	st, err := a.d.Forms.SaveQuiz(r.Context(), u, r.PathValue("id"), in)
	return http.StatusOK, st, err
}

func (a api) remarkQuiz(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Rev int64 `json:"rev"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	n, err := a.d.Forms.MarkAgain(r.Context(), u, r.PathValue("id"), in.Rev)
	return http.StatusOK, map[string]int{"changed": n}, err
}

func (a api) quizPapers(r *http.Request, u auth.User) (int, any, error) {
	list, more, err := a.d.Forms.Papers(r.Context(), u, r.PathValue("id"), r.URL.Query().Get("done") == "true")
	return http.StatusOK, map[string]any{"papers": list, "more": more}, err
}

func (a api) markQuiz(r *http.Request, u auth.User) (int, any, error) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	var in struct {
		Rev    int64          `json:"rev"`
		Points map[string]int `json:"points"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]bool{"ok": true}, a.d.Forms.MarkPaper(r.Context(), u, r.PathValue("id"), id, in.Rev, in.Points)
}

func (a api) ownQuiz(r *http.Request, u auth.User) (int, any, error) {
	own, err := a.d.Forms.OwnResult(r.Context(), u.ID, r.PathValue("id"))
	return http.StatusOK, own, err
}
