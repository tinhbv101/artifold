package web

import (
	"cmp"
	"net/http"
	"slices"
	"teampages/internal/i18n"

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
	v.Page = p
	if err = h.shareLink(r, &v); err != nil {
		h.fail(w, r, err)
		return
	}
	// Sources answers ErrNotFound for a trashed page, whose share dialog still opens.
	if p.DeletedAt == nil {
		if v.Sources, err = h.d.Data.Sources(r.Context(), v.User, p.ID); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if v.AccessRequests, err = h.d.Pages.AccessRequests(r.Context(), v.User, p.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.GroupShares, err = h.d.Pages.ListGroupShares(r.Context(), v.User, p.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Groups, err = h.d.Pages.Groups(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Workspaces, err = h.d.Pages.Workspaces(r.Context(), v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	if p.WorkspaceID != 0 {
		v.WorkspaceName = i18n.Phrase(v.Lang, "(bạn không thuộc không gian này)")
		if i := slices.IndexFunc(v.Workspaces, func(ws pages.Workspace) bool { return ws.ID == p.WorkspaceID }); i >= 0 {
			v.WorkspaceName = v.Workspaces[i].Name
		}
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
	role, err := postedRole(r)
	if err != nil {
		return err
	}
	return h.d.Pages.SetTeamAccess(r.Context(), u, id, role)
}

// postedRole reads "view", "edit" or, for none, "off".
func postedRole(r *http.Request) (pages.Role, error) {
	if s := r.PostFormValue("role"); s != "off" {
		return pages.ParseRole(s)
	}
	return pages.RoleNone, nil
}

// emails suggests whitelisted addresses; htmx sends the input's own name, so "email" is accepted too.
func (h pageHandlers) emails(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	var err error
	v.Emails, err = h.d.Auth.SuggestEmails(r.Context(), cmp.Or(r.URL.Query().Get("q"), r.URL.Query().Get("email")), maxEmailSuggestions)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	render(w, "share", "email-options", http.StatusOK, v)
}
