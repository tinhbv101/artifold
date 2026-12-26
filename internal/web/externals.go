package web

import (
	"net/http"
	"strings"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

var guestRoutes = map[string]bool{
	"POST /settings/theme":               true,
	"GET /{$}":                           true,
	"GET /a/{id}":                        true,
	"GET /a/{id}/frame-url":              true,
	"GET /a/{id}/lock":                   true,
	"GET /a/{id}/export.xlsx":            true,
	"GET /a/{id}/export.csv":             true,
	"GET /a/{id}/export.pdf":             true,
	"GET /a/{id}/export.png":             true,
	"POST /a/{id}/versions":              true,
	"POST /a/{id}/rename":                true,
	"POST /a/{id}/pin":                   true,
	"POST /a/{id}/comments":              true,
	"POST /a/{id}/comments/{cid}/delete": true,
	"POST /a/{id}/comments/{cid}/react":  true,
	"GET /a/{id}/people":                 true,
	"GET /activity":                      true,
	"POST /activity/read":                true,
	"POST /logout":                       true,
	"GET /help":                          true,
	"GET /help/{slug}":                   true,
	"POST /tours/{tour}/done":            true,
	"POST /tours/restart":                true,
	"POST /a/{id}/reminders":             true,
	"POST /reminders/{rid}":              true,
	"POST /reminders/{rid}/delete":       true,
	"GET /my-work":                       true,
	"POST /my-work/done":                 true,
	"POST /my-work/undo":                 true,
	"GET /calendar":                      true,

	"GET /a/{id}/attachments": true, "GET /a/{id}/attachments/{aid}": true, "GET /a/{id}/attachments/{aid}/download": true,
	"GET /a/{id}/form-files": true, "GET /form-files/{fid}": true,
}

func guestGate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, _ := auth.UserFrom(r.Context()); u.External && !guestRoutes[r.Pattern] {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type externalHandlers struct{ pageHandlers }

func (h externalHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /a/{id}/guests", read(h.dialog))
	mux.Handle("POST /a/{id}/guests", write(h.dialogAction(h.invite)))
	mux.Handle("POST /a/{id}/guests/delete", write(h.dialogAction(h.revoke)))
	mux.Handle("GET /admin/guests", read(h.adminOnly(h.admin)))
	mux.Handle("POST /admin/guests/delete", write(h.adminOnly(h.userAction(h.revokeAll))))
}

const dateLayout = "2006-01-02"

func (h externalHandlers) dialog(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	var err error
	if v.Page, err = h.d.Pages.Get(r.Context(), v.User, r.PathValue("id")); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Guests, err = h.d.Pages.PageGuests(r.Context(), v.User, v.Page.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	now := time.Now()
	v.GuestRoles = pages.GuestRoles
	v.GuestDates = [2]string{now.AddDate(0, 0, 1).Format(dateLayout), now.AddDate(0, 0, 364).Format(dateLayout)}
	render(w, "externals", "guests-dialog", http.StatusOK, v)
}

func (h externalHandlers) dialogAction(do func(r *http.Request, u auth.User, id string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		if err := do(r, u, r.PathValue("id")); err != nil {
			h.fail(w, r, err)
			return
		}
		h.dialog(w, r)
	}
}

func (h externalHandlers) invite(r *http.Request, u auth.User, id string) error {
	day, err := time.ParseInLocation(dateLayout, r.PostFormValue("expires"), time.Local)
	if err != nil {
		return i18n.Wrap(pages.ErrInvalid, "ngày hết hạn không hợp lệ")
	}
	return h.d.Pages.InviteGuest(r.Context(), u, id, r.PostFormValue("email"), r.PostFormValue("role"), day.AddDate(0, 0, 1).Add(-time.Second))
}

func (h externalHandlers) revoke(r *http.Request, u auth.User, id string) error {
	return h.d.Pages.RevokeGuest(r.Context(), u, id, r.PostFormValue("email"))
}

func (h externalHandlers) admin(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "common.guests")
	var err error
	if v.Guests, err = h.d.Pages.AllGuests(r.Context(), v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	render(w, "externals", "layout", http.StatusOK, v)
}

func (h externalHandlers) revokeAll(r *http.Request, u auth.User) (string, error) {
	return "/admin/guests", h.d.Pages.RevokeGuestEverywhere(r.Context(), u, r.PostFormValue("email"))
}

func withoutEmails(people []notify.Person) []notify.Person {
	out := make([]notify.Person, 0, len(people))
	for _, p := range people {
		local, _, _ := strings.Cut(auth.NormalizeEmail(p.Email), "@")
		if p.Name == "" || strings.Contains(p.Name, "@") || strings.EqualFold(p.Name, local) {
			p.Name = "Thành viên"
		}
		p.Email, p.Token = "", notify.GuestToken(auth.User{ID: p.ID})
		out = append(out, p)
	}
	return out
}

func mobileStart(google *auth.Flow, logins []*auth.Flow) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("provider")
		if name == "" || name == google.Name {
			google.MobileStart(w, r)
			return
		}
		for _, f := range logins {
			if f.Name == name {
				f.MobileStart(w, r)
				return
			}
		}
		http.NotFound(w, r)
	}
}
