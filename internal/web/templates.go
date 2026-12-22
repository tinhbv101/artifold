package web

import (
	"cmp"
	"net/http"
	"strings"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func (h pageHandlers) createFromTemplate(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	name := r.PostFormValue("template")
	if name == "" {
		h.fail(w, r, i18n.Wrap(pages.ErrInvalid, "chọn một mẫu"))
		return
	}
	if _, team := templates.TeamID(name); team && h.d.TeamTemplates != nil {
		h.createFromTeamTemplate(w, r, u, name)
		return
	}
	title, files, err := templates.Apply(name, cmp.Or(strings.TrimSpace(r.PostFormValue("title")), builtinTitle(reqLang(r), name)), nil)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.d.Pages.Create(r.Context(), u, title, files)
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

func builtinTitle(lang, name string) string {
	for _, t := range templates.List() {
		if t.Name == name {
			return i18n.Phrase(lang, t.Title)
		}
	}
	return ""
}
