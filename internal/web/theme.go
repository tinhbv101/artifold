package web

import (
	"errors"
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/i18n"
)

func (h pageHandlers) setTheme(w http.ResponseWriter, r *http.Request) {
	u := h.data(r, "").User
	err := h.d.Auth.SetTheme(r.Context(), u.ID, r.PostFormValue("theme"))
	if errors.Is(err, auth.ErrBadTheme) {
		http.Error(w, i18n.T(i18n.ForRequest(r, u.Lang), "settings.unsupported_theme"), http.StatusBadRequest)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/keys#theme-title", http.StatusSeeOther)
}
