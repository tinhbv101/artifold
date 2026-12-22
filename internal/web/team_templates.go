package web

import (
	"net/http"
	"strconv"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func (h pageHandlers) createFromTeamTemplate(w http.ResponseWriter, r *http.Request, u auth.User, name string) {
	names, vals := r.PostForm["ph"], r.PostForm["val"]
	if len(names) != len(vals) {
		h.fail(w, r, i18n.Wrap(pages.ErrInvalid, "chỗ điền không khớp"))
		return
	}
	values := make(map[string]string, len(names))
	for i, n := range names {
		values[n] = vals[i]
	}
	p, err := h.d.TeamTemplates.Create(r.Context(), u, name, r.PostFormValue("title"), values)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.placeUnder(r, u, p, r.PostFormValue("parent")); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/a/"+p.ID, http.StatusSeeOther)
}

func (h pageHandlers) saveTemplateDialog(w http.ResponseWriter, r *http.Request) {
	if h.d.TeamTemplates == nil {
		http.NotFound(w, r)
		return
	}
	v := h.data(r, "")
	p, err := h.d.Pages.Get(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if p.MyRole < pages.RoleEdit {
		h.fail(w, r, pages.ErrForbidden)
		return
	}
	if v.Workspaces, err = h.memberWorkspaces(r, v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Page = p
	render(w, "save-template", "save-template-dialog", http.StatusOK, v)
}

func (h pageHandlers) memberWorkspaces(r *http.Request, u auth.User) ([]pages.Workspace, error) {
	all, err := h.d.Pages.Workspaces(r.Context(), u)
	if err != nil || !u.IsAdmin {
		return all, err
	}
	out := []pages.Workspace{}
	for _, ws := range all {
		in, err := h.d.Pages.InWorkspace(r.Context(), u, ws.ID)
		if err != nil {
			return nil, err
		}
		if in {
			out = append(out, ws)
		}
	}
	return out, nil
}

func (h pageHandlers) saveTemplate(w http.ResponseWriter, r *http.Request) {
	if h.d.TeamTemplates == nil {
		http.NotFound(w, r)
		return
	}
	v := h.data(r, "")
	ws, err := strconv.ParseInt(r.PostFormValue("workspace"), 10, 64)
	if err != nil && r.PostFormValue("workspace") != "" {
		h.fail(w, r, i18n.Wrap(pages.ErrInvalid, "không gian không hợp lệ"))
		return
	}
	tt, err := h.d.TeamTemplates.Save(r.Context(), v.User, r.PathValue("id"), r.PostFormValue("name"), r.PostFormValue("description"), ws)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Msg = tt.Title
	render(w, "save-template", "save-template-done", http.StatusOK, v)
}

func (h pageHandlers) deleteTeamTemplate(w http.ResponseWriter, r *http.Request) {
	if h.d.TeamTemplates == nil {
		http.NotFound(w, r)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("tid"), 10, 64)
	if err != nil {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	if err := h.d.TeamTemplates.Delete(r.Context(), u, id); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/new", http.StatusSeeOther)
}
