package web

import (
	"cmp"
	"errors"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

const devicesPath = "/settings/devices"

type deviceHandlers struct{ pageHandlers }

func (h deviceHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+devicesPath, read(h.list))
	mux.Handle("POST "+devicesPath+"/{sid}/end", write(h.end))
	mux.Handle("POST "+devicesPath+"/end-others", write(h.endOthers))
	mux.Handle("POST /admin/sessions/end", write(h.adminOnly(h.endAll)))
}

type deviceRow struct {
	auth.Session
	Name, How string
}

func (h deviceHandlers) row(lang string, s auth.Session) deviceRow {
	unknown := i18n.T(lang, "devices.unknown")
	client := s.Client
	if client == auth.ClientApp {
		client = i18n.T(lang, "devices.app")
	}
	row := deviceRow{Session: s, Name: i18n.T(lang, "devices.unknown_device"), How: s.Method}
	if client != "" || s.System != "" {
		row.Name = i18n.T(lang, "devices.0_on_1", cmp.Or(client, unknown), cmp.Or(s.System, unknown))
	}
	switch s.Method {
	case "":
		row.How = unknown
	case "google":
		row.How = "Google"
	case "passkey":
		row.How = "Passkey"
	}
	for _, f := range h.d.Logins {
		if f.Name == s.Method {
			row.How = f.Label
		}
	}
	return row
}

func (h deviceHandlers) problem(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, auth.ErrNoDevice) || errors.Is(err, auth.ErrNotAllowed) {
		err = pages.ErrNotFound
	}
	h.fail(w, r, err)
}

func (h deviceHandlers) list(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "devices.title")
	list, err := h.d.Auth.Sessions(r.Context(), v.User)
	if err != nil {
		h.problem(w, r, err)
		return
	}
	for _, s := range list {
		v.Devices = append(v.Devices, h.row(v.Lang, s))
	}
	render(w, "devices", "layout", http.StatusOK, v)
}

func (h deviceHandlers) end(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil {
		err = auth.ErrNoDevice
	} else {
		err = h.d.Auth.EndSession(r.Context(), u, id)
	}
	if err != nil {
		h.problem(w, r, err)
		return
	}
	if id == u.Session {
		auth.ClearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, devicesPath, http.StatusSeeOther)
}

func (h deviceHandlers) endOthers(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Auth.EndOtherSessions(r.Context(), u); err != nil {
		h.problem(w, r, err)
		return
	}
	http.Redirect(w, r, devicesPath, http.StatusSeeOther)
}

func (h deviceHandlers) endAll(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Auth.EndAllSessions(r.Context(), u, r.PostFormValue("email")); err != nil {
		h.problem(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/whitelist", http.StatusSeeOther)
}
