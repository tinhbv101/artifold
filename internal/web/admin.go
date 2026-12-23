package web

import (
	"fmt"
	"net/http"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// adminOnly answers 404 to everyone else so the admin pages stay hidden.
func (h pageHandlers) adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if u, _ := auth.UserFrom(r.Context()); !u.IsAdmin {
			h.fail(w, r, pages.ErrNotFound)
			return
		}
		next(w, r)
	}
}

func (h pageHandlers) whitelist(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "nav.members")
	list, err := h.d.Auth.ListAllowed(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if h.d.Passkeys != nil {
		if v.MemberPasskeys, err = h.d.memberPasskeys(r, v.CSRF); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	v.Allowed, v.AdminEmail = list, auth.NormalizeEmail(h.d.Cfg.AdminEmail)
	render(w, "admin", "layout", http.StatusOK, v)
}

func (h pageHandlers) addAllowed(w http.ResponseWriter, r *http.Request) {
	email := auth.NormalizeEmail(r.PostFormValue("email"))
	if !strings.Contains(email, "@") {
		h.fail(w, r, fmt.Errorf("%w: enter an email address", pages.ErrInvalid))
		return
	}
	if err := h.d.Auth.AddAllowed(r.Context(), email); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/whitelist", http.StatusSeeOther)
}

// removeAllowed also ends the user's sessions and keys (see auth.Store.RemoveAllowed).
func (h pageHandlers) removeAllowed(w http.ResponseWriter, r *http.Request) {
	email := auth.NormalizeEmail(r.PostFormValue("email"))
	if email == auth.NormalizeEmail(h.d.Cfg.AdminEmail) {
		h.fail(w, r, fmt.Errorf("%w: the admin email cannot be removed", pages.ErrInvalid))
		return
	}
	if err := h.d.Auth.RemoveAllowed(r.Context(), email); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/whitelist", http.StatusSeeOther)
}
