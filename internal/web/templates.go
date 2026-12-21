package web

import (
	"fmt"
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func (h pageHandlers) createFromTemplate(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	name := r.PostFormValue("template")
	if name == "" {
		h.fail(w, r, fmt.Errorf("%w: chọn một mẫu", pages.ErrInvalid))
		return
	}
	if _, team := templates.TeamID(name); team && h.d.TeamTemplates != nil {
		h.createFromTeamTemplate(w, r, u, name)
		return
	}
	title, files, err := templates.Apply(name, r.PostFormValue("title"), nil)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.d.Pages.Create(r.Context(), u, title, files)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/a/"+p.ID, http.StatusSeeOther)
}
