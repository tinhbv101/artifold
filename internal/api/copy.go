package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func (a api) copyPage(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Title    string `json:"title"`
		KeepMine bool   `json:"keep_mine"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			return 0, nil, err
		}
	}
	id := r.PathValue("id")
	if in.Title == "" {
		src, err := a.d.Pages.Get(r.Context(), u, id)
		if err != nil {
			return 0, nil, err
		}
		in.Title = pages.CopyTitle(reqLang(r), src.Title)
	}
	p, err := a.d.Pages.Copy(r.Context(), u, id, pages.CopyInput{Title: in.Title, KeepMine: in.KeepMine})
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, a.pageJSON(r, p), nil
}
