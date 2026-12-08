package web

import (
	"net/http"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/livedata"
	"teampages/internal/pages"
)

// dataSourcesDialog renders the dialog body; anyone who can view the page sees the list.
func (h pageHandlers) dataSourcesDialog(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	p, err := h.d.Pages.Get(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Sources, err = h.d.Data.Sources(r.Context(), v.User, p.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Page, v.IsOwner = p, p.MyRole == pages.RoleOwner
	if v.IsOwner {
		if v.Notion, err = h.d.Data.Connection(r.Context(), v.User); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	render(w, "data-sources", "data-sources-dialog", http.StatusOK, v)
}

// dataSourceAction runs one owner change, then re-renders the dialog for htmx to swap in.
func (h pageHandlers) dataSourceAction(do func(r *http.Request, u auth.User, id string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		if err := do(r, u, r.PathValue("id")); err != nil {
			h.fail(w, r, err)
			return
		}
		h.dataSourcesDialog(w, r)
	}
}

func (h pageHandlers) addDataSource(r *http.Request, u auth.User, id string) error {
	_, err := h.d.Data.AddSource(r.Context(), u, id, livedata.SourceInput{
		Name:       strings.TrimSpace(r.PostFormValue("name")),
		Notion:     r.PostFormValue("notion"),
		Properties: strings.Split(r.PostFormValue("properties"), "\n"), // blanks and \r are trimmed by the service
	})
	return err
}

func (h pageHandlers) removeDataSource(r *http.Request, u auth.User, id string) error {
	return h.d.Data.RemoveSource(r.Context(), u, id, r.PostFormValue("name"))
}
