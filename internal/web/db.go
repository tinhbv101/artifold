package web

import (
	"context"
	"errors"
	"net/http"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

func (h pageHandlers) exportDB(format string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		h.serveDBExport(w, r, u, format)
	}
}

func (h pageHandlers) serveDBExport(w http.ResponseWriter, r *http.Request, u auth.User, format string) {
	names := func(uid int64) string {
		if p, err := h.d.Auth.UserByID(context.WithoutCancel(r.Context()), uid); err == nil {
			return p.Name
		}
		return "Thành viên"
	}
	err := livedb.ServeExport(w, r, h.d.Live, u.ID, r.PathValue("id"), format, names)
	switch {
	case errors.Is(err, sheet.ErrReadBusy):
		w.Header().Set("Retry-After", "10")
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusServiceUnavailable)
	case errors.Is(err, livedb.ErrTooBig), errors.Is(err, sheet.ErrHeavy):
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusUnprocessableEntity)
	case errors.Is(err, live.ErrNotLive):
		h.fail(w, r, pages.ErrNotFound)
	case err != nil:
		h.fail(w, r, err)
	}
}
