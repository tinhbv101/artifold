package api

import (
	"cmp"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
)

// maxEmailSuggestions matches the web's share autocomplete.
const maxEmailSuggestions = 10

type userJSON struct {
	ID        int64  `json:"id"`
	Email     string `json:"email"`
	Name      string `json:"name"`
	AvatarURL string `json:"avatar_url"`
	IsAdmin   bool   `json:"is_admin"`
}

func toUserJSON(u auth.User) userJSON {
	return userJSON{u.ID, u.Email, u.Name, u.AvatarURL, u.IsAdmin}
}

// token trades a mobile one-time code and its PKCE verifier for a session token; it needs no session.
func (a api) token(r *http.Request, _ auth.User) (int, any, error) {
	var in struct {
		Code     string `json:"code"`
		Verifier string `json:"code_verifier"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	tok, u, err := a.d.Auth.ExchangeMobileCode(r.Context(), in.Code, in.Verifier)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]any{"token": tok, "user": toUserJSON(u)}, nil
}

func (a api) logout(r *http.Request, _ auth.User) (int, any, error) {
	tok, _ := auth.SessionTokenFrom(r.Context())
	return http.StatusNoContent, nil, a.d.Auth.DeleteSession(r.Context(), tok)
}

func (a api) me(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusOK, struct {
		userJSON
		Unread int      `json:"unread"`
		Push   []string `json:"push"`
	}{toUserJSON(u), a.badge(r.Context(), u.ID), append([]string{}, a.d.Push...)}, nil
}

func (a api) sharing(r *http.Request, u auth.User) (int, any, error) {
	id := r.PathValue("id")
	p, err := a.d.Pages.Get(r.Context(), u, id)
	if err != nil {
		return 0, nil, err
	}
	shares, err := a.d.Pages.ListShares(r.Context(), u, id)
	if err != nil {
		return 0, nil, err
	}
	tok, err := a.d.Pages.PublicLink(r.Context(), u, id)
	if err != nil {
		return 0, nil, err
	}
	type shareJSON struct {
		Email string `json:"email"`
		Role  string `json:"role"`
	}
	out := make([]shareJSON, 0, len(shares))
	for _, s := range shares {
		out = append(out, shareJSON{s.Email, wireRoles[s.Role]})
	}
	var public *string
	if tok != "" {
		u := a.publicURL(tok)
		public = &u
	}
	gs, err := a.d.Pages.ListGroupShares(r.Context(), u, id)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]any{"shares": out, "team_role": wireRoles[p.TeamAccess], "public_url": public,
		"group_shares": groupSharesJSON(gs), "workspace_id": optID(p.WorkspaceID)}, nil
}

func (a api) publicURL(tok string) string { return a.d.Cfg.AppOrigin + "/p/" + tok }

func (a api) setShare(r *http.Request, u auth.User) (int, any, error) {
	var in struct{ Email, Role string }
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	role, err := parseRole(in.Role, false)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.SetShare(r.Context(), u, r.PathValue("id"), in.Email, role)
}

func (a api) removeShare(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Pages.RemoveShare(r.Context(), u, r.PathValue("id"), r.PathValue("email"))
}

func (a api) teamAccess(r *http.Request, u auth.User) (int, any, error) {
	var in struct{ Role string }
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	role, err := parseRole(in.Role, true)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.SetTeamAccess(r.Context(), u, r.PathValue("id"), role)
}

func (a api) enablePublicLink(r *http.Request, u auth.User) (int, any, error) {
	id := r.PathValue("id")
	var in struct {
		Confirm string `json:"confirm"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			return 0, nil, err
		}
	}
	o, err := dashboard.EnableLink(r.Context(), a.d.Live, a.d.Pages, u, id, pages.LinkPatch{}, in.Confirm)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]string{"public_url": a.publicURL(o.Token)}, nil
}

func (a api) disablePublicLink(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Pages.DisablePublicLink(r.Context(), u, r.PathValue("id"))
}

func (a api) linkOptionsJSON(o pages.LinkOptions) map[string]any {
	var exp *string
	if !o.ExpiresAt.IsZero() {
		d := o.ExpiresAt.In(pages.LinkZone).AddDate(0, 0, -1).Format("2006-01-02")
		exp = &d
	}
	var opens *string
	if !o.OpensAt.IsZero() {
		at := ts(o.OpensAt)
		opens = &at
	}
	var url *string
	if o.Token != "" {
		u := a.publicURL(o.Token)
		url = &u
	}
	return map[string]any{"public_url": url, "expires": exp, "opens_at": opens, "has_password": o.HasPassword, "guest_comments": o.GuestComments}
}

func (a api) publicLinkOptions(r *http.Request, u auth.User) (int, any, error) {
	o, err := a.d.Pages.PublicLinkOptions(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, a.linkOptionsJSON(o), nil
}

func (a api) patchPublicLink(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Expires       *string `json:"expires"`
		OpensAt       *string `json:"opens_at"`
		Password      string  `json:"password"`
		ClearPassword bool    `json:"clear_password"`
		GuestComments *bool   `json:"guest_comments"`
		Confirm       string  `json:"confirm"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	if err := dashboard.ConfirmLinkTimes(r.Context(), a.d.Live, a.d.Pages, u, r.PathValue("id"), in.Expires, in.OpensAt, in.Confirm); err != nil {
		return 0, nil, err
	}
	o, err := a.d.Pages.PatchPublicLinkOptions(r.Context(), u, r.PathValue("id"), pages.LinkPatch{
		Expires: in.Expires, OpensAt: in.OpensAt, Password: in.Password, ClearPassword: in.ClearPassword, GuestComments: in.GuestComments})
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, a.linkOptionsJSON(o), nil
}

func (a api) emails(r *http.Request, _ auth.User) (int, any, error) {
	list, err := a.d.Auth.SuggestEmails(r.Context(), r.URL.Query().Get("q"), maxEmailSuggestions)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]any{"emails": list}, nil
}

type keyJSON struct {
	ID         int64   `json:"id"`
	Name       string  `json:"name"`
	Prefix     string  `json:"prefix"`
	Scope      string  `json:"scope"`
	CreatedAt  string  `json:"created_at"`
	LastUsedAt *string `json:"last_used_at"`
	RevokedAt  *string `json:"revoked_at"`
}

func toKeyJSON(k apikey.Key) keyJSON {
	return keyJSON{k.ID, k.Name, k.Prefix, k.Scope, ts(k.CreatedAt), optTS(k.LastUsedAt), optTS(k.RevokedAt)}
}

func (a api) listKeys(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Keys.List(r.Context(), u.ID)
	if err != nil {
		return 0, nil, err
	}
	out := make([]keyJSON, 0, len(list))
	for _, k := range list {
		out = append(out, toKeyJSON(k))
	}
	return http.StatusOK, map[string]any{"keys": out}, nil
}

// createKey returns the plaintext key once; only its hash is stored.
func (a api) createKey(r *http.Request, u auth.User) (int, any, error) {
	var in struct{ Name, Scope string }
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	plain, k, err := a.d.Keys.CreateScoped(r.Context(), u.ID, in.Name, cmp.Or(in.Scope, apikey.ScopeFull))
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, map[string]any{"key": plain, "item": toKeyJSON(k)}, nil
}

func (a api) revokeKey(r *http.Request, u auth.User) (int, any, error) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return 0, nil, apikey.ErrNotFound
	}
	return http.StatusNoContent, nil, a.d.Keys.Revoke(r.Context(), u.ID, id)
}

func (a api) whitelist(r *http.Request, _ auth.User) (int, any, error) {
	list, err := a.d.Auth.ListAllowed(r.Context())
	if err != nil {
		return 0, nil, err
	}
	type allowedJSON struct {
		Email   string `json:"email"`
		AddedAt string `json:"added_at"`
	}
	out := make([]allowedJSON, 0, len(list))
	for _, e := range list {
		out = append(out, allowedJSON{e.Email, ts(e.AddedAt)})
	}
	return http.StatusOK, map[string]any{"allowed": out, "admin_email": auth.NormalizeEmail(a.d.Cfg.AdminEmail)}, nil
}

func (a api) addAllowed(r *http.Request, _ auth.User) (int, any, error) {
	var in struct{ Email string }
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	email := auth.NormalizeEmail(in.Email)
	if !strings.Contains(email, "@") {
		return 0, nil, fmt.Errorf("%w: enter an email address", pages.ErrInvalid)
	}
	return http.StatusNoContent, nil, a.d.Auth.AddAllowed(r.Context(), email)
}

// removeAllowed also ends the user's sessions and keys (see auth.Store.RemoveAllowed).
func (a api) removeAllowed(r *http.Request, _ auth.User) (int, any, error) {
	email := auth.NormalizeEmail(r.PathValue("email"))
	if email == auth.NormalizeEmail(a.d.Cfg.AdminEmail) {
		return 0, nil, fmt.Errorf("%w: the admin email cannot be removed", pages.ErrInvalid)
	}
	return http.StatusNoContent, nil, a.d.Auth.RemoveAllowed(r.Context(), email)
}
