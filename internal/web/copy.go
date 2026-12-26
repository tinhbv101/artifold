package web

import (
	"crypto/rand"
	"net/http"

	"teampages/internal/pages"
)

type copyHandlers struct{ pageHandlers }

func (h copyHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /a/{id}/copy", read(h.dialog))
	mux.Handle("POST /a/{id}/copy", write(h.make))
}

func (h copyHandlers) dialog(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	var err error
	if v.Page, err = h.d.Pages.Get(r.Context(), v.User, r.PathValue("id")); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Page.DeletedAt != nil {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	v.Msg = pages.CopyTitle(v.Lang, v.Page.Title)
	v.CopyOnce = rand.Text()
	render(w, "copy", "copy-dialog", http.StatusOK, v)
}

func (h copyHandlers) make(w http.ResponseWriter, r *http.Request) {
	u := h.data(r, "").User
	p, err := h.d.Pages.Copy(r.Context(), u, r.PathValue("id"), pages.CopyInput{Title: r.PostFormValue("title"), KeepMine: r.PostFormValue("keep_mine") == "1", Once: r.PostFormValue("once")})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/a/"+p.ID, http.StatusSeeOther)
}
