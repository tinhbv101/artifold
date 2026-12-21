package web

import (
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// commentAction runs one change, then re-renders the list for htmx or returns a plain form to the page.
func (h pageHandlers) commentAction(do func(r *http.Request, u auth.User, id string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := h.data(r, "")
		id := r.PathValue("id")
		if err := do(r, v.User, id); err != nil {
			h.fail(w, r, err)
			return
		}
		if r.Header.Get("HX-Request") != "true" {
			http.Redirect(w, r, "/a/"+id+"#comments", http.StatusSeeOther)
			return
		}
		p, err := h.d.Pages.Get(r.Context(), v.User, id)
		if err == nil {
			v.Page = p
			v.Comments, err = h.d.Pages.ListComments(r.Context(), v.User, id)
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		render(w, "view", "comments", http.StatusOK, v)
	}
}

func (h pageHandlers) deleteComment(r *http.Request, u auth.User, id string) error {
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil {
		return pages.ErrNotFound
	}
	return h.d.Pages.DeleteComment(r.Context(), u, id, cid)
}

func (h pageHandlers) reactComment(r *http.Request, u auth.User, id string) error {
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil {
		return pages.ErrNotFound
	}
	return h.d.Pages.ToggleReaction(r.Context(), u, id, cid, r.PostFormValue("emoji"))
}
