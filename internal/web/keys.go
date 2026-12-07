package web

import (
	"fmt"
	"net/http"
	"strconv"

	"teampages/internal/apikey"
)

func (h pageHandlers) keys(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "API keys")
	list, err := h.d.Keys.List(r.Context(), v.User.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Keys = list
	w.Header().Set("Cache-Control", "no-store")
	render(w, "keys", "layout", http.StatusOK, v)
}

// createKey shows the plaintext once; the response must not be cached.
func (h pageHandlers) createKey(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "API keys")
	plain, k, err := h.d.Keys.Create(r.Context(), v.User.ID, r.PostFormValue("name"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Keys, err = h.d.Keys.List(r.Context(), v.User.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	v.NewKey, v.NewKeyName = plain, k.Name
	v.Command = fmt.Sprintf(`claude mcp add --transport http pages %s/mcp --header "Authorization: Bearer %s"`, h.d.Cfg.AppOrigin, plain)
	w.Header().Set("Cache-Control", "no-store")
	render(w, "keys", "key-created", http.StatusOK, v)
}

func (h pageHandlers) revokeKey(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		h.fail(w, r, apikey.ErrNotFound)
		return
	}
	if err := h.d.Keys.Revoke(r.Context(), v.User.ID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/keys", http.StatusSeeOther)
}
