package web

import "net/http"

// pin toggles the viewer's pin; htmx callers in the card list get 204 and a refresh of the rows.
func (h pageHandlers) pin(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	id := r.PathValue("id")
	if err := h.d.Pages.Pin(r.Context(), v.User, id, r.PostFormValue("on") == "1"); err != nil {
		h.fail(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		w.Header().Set("HX-Trigger", "refresh")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, "/a/"+id, http.StatusSeeOther)
}
