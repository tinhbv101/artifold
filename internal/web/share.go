package web

import (
	"cmp"
	"net/http"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// maxEmailSuggestions caps the whitelist datalist so it never dumps the whole team.
const maxEmailSuggestions = 10

// shareDialog renders the dialog body; ListShares limits it to the owner.
func (h pageHandlers) shareDialog(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	p, err := h.d.Pages.Get(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	shares, err := h.d.Pages.ListShares(r.Context(), v.User, p.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if v.PublicToken, err = h.d.Pages.PublicLink(r.Context(), v.User, p.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Page, v.Shares = p, shares
	render(w, "share", "share-dialog", http.StatusOK, v)
}

// shareAction runs one owner change, then re-renders the dialog for htmx to swap in.
func (h pageHandlers) shareAction(do func(r *http.Request, u auth.User, id string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		if err := do(r, u, r.PathValue("id")); err != nil {
			h.fail(w, r, err)
			return
		}
		h.shareDialog(w, r)
	}
}

func (h pageHandlers) addShare(r *http.Request, u auth.User, id string) error {
	role, err := pages.ParseRole(r.PostFormValue("role"))
	if err != nil {
		return err
	}
	return h.d.Pages.SetShare(r.Context(), u, id, r.PostFormValue("email"), role)
}

func (h pageHandlers) removeShare(r *http.Request, u auth.User, id string) error {
	return h.d.Pages.RemoveShare(r.Context(), u, id, r.PostFormValue("email"))
}

func (h pageHandlers) teamAccess(r *http.Request, u auth.User, id string) error {
	role, s := pages.RoleNone, r.PostFormValue("role")
	if s != "off" {
		var err error
		if role, err = pages.ParseRole(s); err != nil {
			return err
		}
	}
	return h.d.Pages.SetTeamAccess(r.Context(), u, id, role)
}

// emails suggests whitelisted addresses; htmx sends the input's own name, so "email" is accepted too.
func (h pageHandlers) emails(w http.ResponseWriter, r *http.Request) {
	q := auth.NormalizeEmail(cmp.Or(r.URL.Query().Get("q"), r.URL.Query().Get("email")))
	allowed, err := h.d.Auth.ListAllowed(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// The admin is always allowed but may not be in the table.
	admin := auth.NormalizeEmail(h.d.Cfg.AdminEmail)
	all := []string{admin}
	for _, a := range allowed {
		if a.Email != admin {
			all = append(all, a.Email)
		}
	}
	v := h.data(r, "")
	for _, e := range all {
		if len(v.Emails) == maxEmailSuggestions {
			break
		}
		if strings.Contains(e, q) {
			v.Emails = append(v.Emails, e)
		}
	}
	render(w, "share", "email-options", http.StatusOK, v)
}
