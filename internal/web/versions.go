package web

import (
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// pageAt loads the page and the version named by ?v=, which must exist; no ?v= means the current one.
func (h pageHandlers) pageAt(r *http.Request, u auth.User) (pages.Page, int, error) {
	p, err := h.d.Pages.Get(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return pages.Page{}, 0, err
	}
	raw := r.URL.Query().Get("v")
	if raw == "" {
		return p, p.CurrentVersion, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 1 || v > p.CurrentVersion {
		return pages.Page{}, 0, pages.ErrNotFound
	}
	if _, err := h.d.Pages.VersionAuthor(r.Context(), p.ID, v); err != nil {
		return pages.Page{}, 0, err
	}
	return p, v, nil
}

// versionsDialog renders the history list for the dialog on the view page.
func (h pageHandlers) versionsDialog(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	p, err := h.d.Pages.Get(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	versions, err := h.d.Pages.ListVersions(r.Context(), v.User, p.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Page, v.Versions, v.CanEdit = p, versions, p.MyRole >= pages.RoleEdit && p.DeletedAt == nil && p.LockedAt == nil
	v.IsOwner = p.MyRole == pages.RoleOwner && v.CanEdit
	for _, x := range versions {
		if !x.Kept {
			v.OldVersions, v.OldBytes = v.OldVersions+1, v.OldBytes+x.SizeBytes
		}
	}
	render(w, "versions", "versions-dialog", http.StatusOK, v)
}

func (h pageHandlers) restoreVersion(r *http.Request, u auth.User, id string) (string, error) {
	n, err := strconv.Atoi(r.PathValue("v"))
	if err != nil {
		return "", pages.ErrNotFound
	}
	_, err = h.d.Pages.RestoreVersion(r.Context(), u, id, n)
	return "/a/" + id, err
}

// deleteVersion deletes the version in the path, or without one every old version, and shows the list again.
func (h pageHandlers) deleteVersion(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := r.PathValue("id"), error(nil)
	if raw := r.PathValue("v"); raw == "" {
		err = h.d.Pages.DeleteOldVersions(r.Context(), u, id)
	} else if n, bad := strconv.Atoi(raw); bad != nil || n < 1 {
		err = pages.ErrNotFound
	} else {
		err = h.d.Pages.DeleteVersion(r.Context(), u, id, n)
	}
	switch {
	case err != nil:
		h.fail(w, r, err)
	case r.Header.Get("HX-Request") == "true":
		h.versionsDialog(w, r)
	default:
		http.Redirect(w, r, "/a/"+id, http.StatusSeeOther)
	}
}
