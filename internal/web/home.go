package web

import (
	"net/http"
	"slices"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

const (
	shelfFrom = 7
	shelfMax  = 8
)

type filterChip struct{ Label, URL string }

// Chips lists the active filters, each with the list address that drops only that one.
func (o organizeView) Chips(lang string) []filterChip {
	f := o.Filter
	var out []filterChip
	add := func(label string, drop func(*pages.ListFilter)) {
		left := f
		drop(&left)
		out = append(out, filterChip{label, listURL(left, "")})
	}
	if f.Workspace != 0 {
		name := ""
		if i := slices.IndexFunc(o.Workspaces, func(w pages.Workspace) bool { return w.ID == f.Workspace }); i >= 0 {
			name = o.Workspaces[i].Name
		}
		add(name, func(l *pages.ListFilter) { l.Workspace = 0 })
	}
	if f.Kind != "" {
		label := f.Kind
		if i := slices.IndexFunc(o.Kinds, func(k tab) bool { return k.Key == f.Kind }); i >= 0 {
			label = i18n.Phrase(lang, o.Kinds[i].Label)
		}
		add(label, func(l *pages.ListFilter) { l.Kind = "" })
	}
	if f.Owner != "" {
		label := f.Owner
		if i := slices.IndexFunc(o.Owners, func(p pages.Person) bool { return p.Email == f.Owner && p.Name != "" }); i >= 0 {
			label = o.Owners[i].Name
		}
		add(label, func(l *pages.ListFilter) { l.Owner = "" })
	}
	if f.Tag != "" {
		add("#"+f.Tag, func(l *pages.ListFilter) { l.Tag = "" })
	}
	if f.Folder != 0 {
		add(o.FolderName(f.Folder), func(l *pages.ListFilter) { l.Folder = 0 })
	}
	if f.Review != "" {
		add(i18n.Phrase(lang, pages.ReviewLabel(f.Review)), func(l *pages.ListFilter) { l.Review = "" })
	}
	if f.Locked {
		add(i18n.T(lang, "lock.locked"), func(l *pages.ListFilter) { l.Locked = false })
	}
	if f.Outdated {
		add(i18n.T(lang, "freshness.outdated"), func(l *pages.ListFilter) { l.Outdated = false })
	}
	if !f.From.IsZero() {
		add(i18n.T(lang, "list.from_0", f.From.Format(dayLayouts[lang])), func(l *pages.ListFilter) { l.From = time.Time{} })
	}
	if !f.To.IsZero() {
		add(i18n.T(lang, "list.to_0", f.To.Format(dayLayouts[lang])), func(l *pages.ListFilter) { l.To = time.Time{} })
	}
	return out
}

// shelf is the row above a long list: pinned pages, then those opened last.
func (h pageHandlers) shelf(r *http.Request, u auth.User, f pages.ListFilter, list []pages.Page) ([]pages.Page, error) {
	if u.External || f.Tab != pages.TabMine || f.Query != "" || f.Narrowed() || len(list) < shelfFrom || r.URL.Query().Has("after") {
		return nil, nil
	}
	recent, err := h.d.Pages.Recent(r.Context(), u, shelfMax)
	if err != nil {
		return nil, err
	}
	pinned := slices.DeleteFunc(slices.Clone(list), func(p pages.Page) bool { return !p.Pinned })
	out := []pages.Page{}
	for _, p := range slices.Concat(pinned, recent) {
		if len(out) < shelfMax && !slices.ContainsFunc(out, func(q pages.Page) bool { return q.ID == p.ID }) {
			out = append(out, p)
		}
	}
	return out, nil
}

type templateGroup struct {
	Kind, Label string
	Templates   []templates.Template
}

func templateGroups() []templateGroup {
	var out []templateGroup
	for _, t := range templates.List() {
		i := slices.IndexFunc(out, func(g templateGroup) bool { return g.Kind == t.Kind })
		if i < 0 {
			label := t.Kind
			if k := slices.IndexFunc(kindOptions, func(k tab) bool { return k.Key == t.Kind }); k >= 0 {
				label = kindOptions[k].Label
			}
			i = len(out)
			out = append(out, templateGroup{Kind: t.Kind, Label: label})
		}
		out[i].Templates = append(out[i].Templates, t)
	}
	return out
}
