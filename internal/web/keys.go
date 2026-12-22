package web

import (
	"cmp"
	"fmt"
	"net/http"
	"strconv"

	"teampages/internal/apikey"
	"teampages/internal/livedata"
)

func (h pageHandlers) keys(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "nav.settings")
	list, err := h.d.Keys.List(r.Context(), v.User.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Notion, err = h.d.Data.Connection(r.Context(), v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Keys = list
	if v.Used, err = h.d.Pages.Usage(r.Context(), v.User.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Quota, err = h.d.Pages.Quota(r.Context(), v.User.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.digestSettings(&v, r); err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "keys", "layout", http.StatusOK, v)
}

// createKey shows the plaintext once; the response must not be cached.
func (h pageHandlers) createKey(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "nav.settings")
	plain, k, err := h.d.Keys.CreateScoped(r.Context(), v.User.ID, r.PostFormValue("name"), cmp.Or(r.PostFormValue("scope"), apikey.ScopeFull))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Keys, err = h.d.Keys.List(r.Context(), v.User.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	v.NewKey, v.NewKeyName = plain, k.Name
	if k.Scope != apikey.ScopeClips {
		v.Command = fmt.Sprintf(`claude mcp add --transport http pages %s/mcp --header "Authorization: Bearer %s"`, h.d.Cfg.AppOrigin, plain)
	}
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

// connectNotion connects or replaces the token; the response never echoes it.
func (h pageHandlers) connectNotion(w http.ResponseWriter, r *http.Request) {
	u := h.data(r, "").User
	unreadable, err := h.d.Data.Connect(r.Context(), u, r.PostFormValue("token"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.notionSection(w, r, unreadable)
}

func (h pageHandlers) disconnectNotion(w http.ResponseWriter, r *http.Request) {
	if err := h.d.Data.Disconnect(r.Context(), h.data(r, "").User); err != nil {
		h.fail(w, r, err)
		return
	}
	h.notionSection(w, r, nil)
}

func (h pageHandlers) notionSection(w http.ResponseWriter, r *http.Request, unreadable []livedata.Source) {
	v := h.data(r, "nav.settings")
	var err error
	if v.Notion, err = h.d.Data.Connection(r.Context(), v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Unreadable = unreadable
	w.Header().Set("Cache-Control", "no-store")
	render(w, "keys", "notion-section", http.StatusOK, v)
}
