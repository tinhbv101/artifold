package web

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func optionalID(r *http.Request, key string) (int64, error) {
	v := r.PostFormValue(key)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%w: %s %q", pages.ErrInvalid, key, v)
	}
	return n, nil
}

func pathID(r *http.Request, key string) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue(key), 10, 64)
	if err != nil || n < 1 {
		return 0, pages.ErrNotFound
	}
	return n, nil
}

func (h pageHandlers) userIDByEmail(r *http.Request) (int64, error) {
	email := auth.NormalizeEmail(r.PostFormValue("email"))
	ok, err := h.d.Auth.IsAllowed(r.Context(), email)
	if err != nil {
		return 0, err
	}
	u, err := h.d.Auth.UserByEmail(r.Context(), email)
	if !ok || errors.Is(err, sql.ErrNoRows) {
		return 0, i18n.Wrap(pages.ErrInvalid, "{0} chưa có trong danh sách thành viên hoặc chưa đăng nhập lần nào", strconv.Quote(email))
	}
	return u.ID, err
}

func (h pageHandlers) adminGroups(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "title.groups")
	var err error
	if v.Groups, err = h.d.Pages.Groups(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	render(w, "groups", "layout", http.StatusOK, v)
}

func (h pageHandlers) adminWorkspaces(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "title.workspaces")
	var err error
	if v.Workspaces, err = h.d.Pages.Workspaces(r.Context(), v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Groups, err = h.d.Pages.Groups(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Retentions, err = h.d.Pages.Retentions(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	if h.d.Glossary != nil {
		if v.WorkspaceTerms, err = h.d.Glossary.CountByWorkspace(r.Context(), v.User); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	render(w, "workspaces", "layout", http.StatusOK, v)
}

func (h pageHandlers) createGroup(r *http.Request, u auth.User) (string, error) {
	_, err := h.d.Pages.CreateGroup(r.Context(), u, r.PostFormValue("name"))
	return "/admin/groups", err
}

func (h pageHandlers) deleteGroup(r *http.Request, u auth.User) (string, error) {
	gid, err := pathID(r, "gid")
	if err != nil {
		return "", err
	}
	return "/admin/groups", h.d.Pages.DeleteGroup(r.Context(), u, gid)
}

func (h pageHandlers) addGroupMember(r *http.Request, u auth.User) (string, error) {
	gid, err := pathID(r, "gid")
	if err != nil {
		return "", err
	}
	uid, err := h.userIDByEmail(r)
	if err != nil {
		return "", err
	}
	return "/admin/groups", h.d.Pages.AddGroupMember(r.Context(), u, gid, uid)
}

func (h pageHandlers) removeGroupMember(r *http.Request, u auth.User) (string, error) {
	gid, err := pathID(r, "gid")
	if err != nil {
		return "", err
	}
	uid, err := optionalID(r, "user")
	if err != nil {
		return "", err
	}
	return "/admin/groups", h.d.Pages.RemoveGroupMember(r.Context(), u, gid, uid)
}

func (h pageHandlers) createWorkspace(r *http.Request, u auth.User) (string, error) {
	_, err := h.d.Pages.CreateWorkspace(r.Context(), u, r.PostFormValue("name"))
	return "/admin/workspaces", err
}

func (h pageHandlers) deleteWorkspace(r *http.Request, u auth.User) (string, error) {
	wid, err := pathID(r, "wid")
	if err != nil {
		return "", err
	}
	return "/admin/workspaces", h.d.Pages.DeleteWorkspace(r.Context(), u, wid)
}

func (h pageHandlers) workspaceMember(r *http.Request) (int64, int64, int64, error) {
	wid, err := pathID(r, "wid")
	if err != nil {
		return 0, 0, 0, err
	}
	gid, err := optionalID(r, "group")
	if err != nil {
		return 0, 0, 0, err
	}
	uid, err := optionalID(r, "user")
	if err != nil {
		return 0, 0, 0, err
	}
	if gid == 0 && uid == 0 && r.PostFormValue("email") != "" {
		uid, err = h.userIDByEmail(r)
	}
	return wid, uid, gid, err
}

func (h pageHandlers) addWorkspaceMember(r *http.Request, u auth.User) (string, error) {
	wid, uid, gid, err := h.workspaceMember(r)
	if err != nil {
		return "", err
	}
	return "/admin/workspaces", h.d.Pages.AddWorkspaceMember(r.Context(), u, wid, uid, gid)
}

func (h pageHandlers) removeWorkspaceMember(r *http.Request, u auth.User) (string, error) {
	wid, uid, gid, err := h.workspaceMember(r)
	if err != nil {
		return "", err
	}
	return "/admin/workspaces", h.d.Pages.RemoveWorkspaceMember(r.Context(), u, wid, uid, gid)
}

func (h pageHandlers) setGroupShare(r *http.Request, u auth.User, id string) error {
	gid, err := optionalID(r, "group")
	if err != nil {
		return err
	}
	role := pages.RoleNone
	if s := r.PostFormValue("role"); s != "off" {
		if role, err = pages.ParseRole(s); err != nil {
			return err
		}
	}
	return h.d.Pages.SetGroupShare(r.Context(), u, id, gid, role)
}

func (h pageHandlers) moveWorkspace(r *http.Request, u auth.User, id string) error {
	wid, err := optionalID(r, "workspace")
	if err != nil {
		return err
	}
	return h.d.Pages.MoveToWorkspace(r.Context(), u, id, wid, r.PostFormValue("confirm"))
}
