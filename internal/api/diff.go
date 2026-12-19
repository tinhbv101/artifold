package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/pagediff"
)

func (a api) pageDiff(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	res, err := pagediff.Compare(r.Context(), a.d.Pages, a.d.Live, u, r.PathValue("id"), q.Get("from"), q.Get("to"))
	if err != nil {
		return liveFail(err)
	}
	return http.StatusOK, res, nil
}
