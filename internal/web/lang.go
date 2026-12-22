package web

import (
	"bytes"
	"errors"
	"net/http"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
)

func (h pageHandlers) setLang(w http.ResponseWriter, r *http.Request) {
	u := h.data(r, "").User
	err := h.d.Auth.SetLang(r.Context(), u.ID, r.PostFormValue("lang"))
	if errors.Is(err, auth.ErrBadLang) {
		http.Error(w, i18n.T(i18n.ForRequest(r, u.Lang), "settings.unsupported_language"), http.StatusBadRequest)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/keys#lang-title", http.StatusSeeOther)
}

var enScript = i18n.Script(i18n.EN)

func scriptCatalog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(enScript))
}

// reqLang is the signed-in user's language, or the browser's when signed out.
func reqLang(r *http.Request) string {
	u, _ := auth.UserFrom(r.Context())
	return i18n.ForRequest(r, u.Lang)
}

func phraseMap(lang string, m map[string]string) map[string]string {
	if lang != i18n.EN {
		return m
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = i18n.Phrase(lang, v)
	}
	return out
}
