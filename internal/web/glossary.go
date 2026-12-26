package web

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/glossary"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

const (
	glossaryPath  = "/glossary"
	glossaryPart  = 100
	wholeTeamOnly = "team"
)

type glossaryHandlers struct{ pageHandlers }

func (h glossaryHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /glossary", read(h.list))
	mux.Handle("GET /glossary/form", read(h.form))
	mux.Handle("POST /glossary", write(h.save))
	mux.Handle("POST /glossary/{tid}", write(h.save))
	mux.Handle("POST /glossary/{tid}/delete", write(h.userAction(h.remove)))
	mux.Handle("POST /settings/glossary", write(h.userAction(h.show)))
	mux.Handle("GET /a/{id}/glossary", read(h.forPage))
}

type glossaryView struct {
	Terms           []glossary.Term
	Places          []glossary.Place
	Total           int
	Query, Place    string
	MoreURL         string
	Shown           bool
	Form            *glossaryForm
	Limits          glossaryLimits
	Any             bool
	SelectedPlaceID int64
}

type glossaryLimits struct{ Term, Meaning, Spellings int }

type glossaryForm struct {
	ID                             int64
	Term, Spellings, Meaning, Page string
	Workspace                      int64
	Version                        int64
	PageWas                        string
	Typed                          *glossaryForm
	Error, Same, SameURL           string
	Dialog                         bool
}

// PlaceName names a workspace of the reader, or gives other.
func (v *glossaryView) PlaceName(id int64, other string) string {
	for _, p := range v.Places {
		if p.ID == id {
			return p.Name
		}
	}
	return other
}

func (h glossaryHandlers) view(r *http.Request) (viewData, error) {
	v := h.data(r, "glossary.title")
	places, err := h.d.Glossary.Places(r.Context(), v.User)
	v.Glossary = &glossaryView{Places: places, Limits: glossaryLimits{glossary.MaxTerm, glossary.MaxMeaning, glossary.MaxSpellings}}
	return v, err
}

func (h glossaryHandlers) list(w http.ResponseWriter, r *http.Request) {
	v, err := h.view(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	g, in := v.Glossary, r.URL.Query()
	all, err := h.d.Glossary.List(r.Context(), v.User)
	if err == nil {
		g.Shown, err = h.d.Glossary.Shown(r.Context(), v.User)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	g.Any, g.Query, g.Place = len(all) > 0, in.Get("q"), in.Get("ws")
	g.SelectedPlaceID, _ = strconv.ParseInt(g.Place, 10, 64)
	g.Terms = slices.DeleteFunc(glossary.Search(all, g.Query), func(t glossary.Term) bool {
		return g.Place == wholeTeamOnly && t.WorkspaceID != 0 || g.SelectedPlaceID != 0 && t.WorkspaceID != g.SelectedPlaceID
	})
	g.Total = len(g.Terms)
	show, _ := strconv.Atoi(in.Get("show"))
	show = max(show, glossaryPart)
	if g.Total > show {
		g.Terms, g.MoreURL = g.Terms[:show], glossaryPath+"?"+url.Values{"q": {g.Query}, "ws": {g.Place}, "show": {strconv.Itoa(show + glossaryPart)}}.Encode()
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "glossary", "layout", http.StatusOK, v)
}

func (h glossaryHandlers) form(w http.ResponseWriter, r *http.Request) {
	in := r.URL.Query()
	u, _ := auth.UserFrom(r.Context())
	f := &glossaryForm{Term: in.Get("term")}
	f.Workspace, _ = strconv.ParseInt(in.Get("workspace"), 10, 64)
	if in.Has("id") {
		id, err := strconv.ParseInt(in.Get("id"), 10, 64)
		if err != nil {
			h.fail(w, r, pages.ErrNotFound)
			return
		}
		t, err := h.d.Glossary.Get(r.Context(), u, id)
		if err == nil && !t.CanEdit {
			err = pages.ErrForbidden
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		f = h.formOf(t)
	}
	h.renderForm(w, r, http.StatusOK, f)
}

func (h glossaryHandlers) formOf(t glossary.Term) *glossaryForm {
	f := &glossaryForm{ID: t.ID, Version: t.Version, Term: t.Term, Spellings: strings.Join(t.Spellings, "\n"), Meaning: t.Meaning, Workspace: t.WorkspaceID}
	if t.PageID != "" {
		f.Page = h.d.Cfg.AppOrigin + "/a/" + t.PageID
		f.PageWas = f.Page
	}
	return f
}

func (h glossaryHandlers) update(r *http.Request, u auth.User, f *glossaryForm, spellings []string, page string) (glossary.Term, error) {
	in := glossary.Patch{Version: &f.Version, Term: &f.Term, Spellings: &spellings, Meaning: &f.Meaning, Workspace: &f.Workspace}
	if page != pageRef(f.PageWas) {
		in.Page = &page
	}
	return h.d.Glossary.Update(r.Context(), u, f.ID, in)
}

func (h glossaryHandlers) stale(w http.ResponseWriter, r *http.Request, u auth.User, typed *glossaryForm) {
	t, err := h.d.Glossary.Get(r.Context(), u, typed.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f := h.formOf(t)
	f.Typed = typed
	h.renderForm(w, r, http.StatusConflict, f)
}

func (h glossaryHandlers) renderForm(w http.ResponseWriter, r *http.Request, status int, f *glossaryForm) {
	v, err := h.view(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f.Dialog, v.Glossary.Form = r.Header.Get("HX-Request") == "true", f
	w.Header().Set("Cache-Control", "no-store")
	if f.Dialog {
		render(w, "glossary", "glossary-form", status, v)
		return
	}
	render(w, "glossary", "layout", status, v)
}

func (h glossaryHandlers) save(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f := &glossaryForm{Term: r.PostFormValue("term"), Spellings: r.PostFormValue("spellings"), Meaning: r.PostFormValue("meaning"), Page: strings.TrimSpace(r.PostFormValue("page"))}
	var err error
	if r.PathValue("tid") != "" {
		if f.ID, err = pathID(r, "tid"); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if f.Workspace, err = optionalID(r, "workspace"); err != nil {
		h.fail(w, r, err)
		return
	}
	spellings, page := strings.Split(f.Spellings, "\n"), pageRef(f.Page)
	var t glossary.Term
	if f.ID == 0 {
		t, err = h.d.Glossary.Add(r.Context(), u, glossary.Input{Term: f.Term, Spellings: spellings, Meaning: f.Meaning, Workspace: f.Workspace, Page: page})
	} else {
		f.PageWas = r.PostFormValue("page_was")
		f.Version, _ = strconv.ParseInt(r.PostFormValue("version"), 10, 64)
		t, err = h.update(r, u, f, spellings, page)
	}
	if errors.Is(err, glossary.ErrStale) {
		h.stale(w, r, u, f)
		return
	}
	if errors.Is(err, pages.ErrInvalid) {
		var same *glossary.DuplicateError
		if errors.As(err, &same) {
			f.Same, f.SameURL = same.Term, termURL(same.Term, same.ID)
		}
		f.Error = strings.TrimPrefix(strings.TrimPrefix(i18n.LocalizePage(err, reqLang(r)), pages.ErrInvalid.Error()), ": ")
		h.renderForm(w, r, http.StatusBadRequest, f)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, termURL(t.Term, t.ID), http.StatusSeeOther)
}

func termURL(term string, id int64) string {
	return glossaryPath + "?q=" + url.QueryEscape(term) + "&show=" + strconv.Itoa(glossary.MaxTerms) + "#term-" + strconv.FormatInt(id, 10)
}

func (h glossaryHandlers) remove(r *http.Request, u auth.User) (string, error) {
	id, err := pathID(r, "tid")
	if err != nil {
		return "", err
	}
	return glossaryPath, h.d.Glossary.Delete(r.Context(), u, id)
}

func (h glossaryHandlers) show(r *http.Request, u auth.User) (string, error) {
	return glossaryPath, h.d.Glossary.SetShown(r.Context(), u, r.PostFormValue("on") == "1")
}

type pageTerm struct {
	ID      int64     `json:"id"`
	Term    string    `json:"term"`
	Also    []string  `json:"also,omitempty"`
	Meaning string    `json:"meaning"`
	Place   string    `json:"place,omitempty"`
	Page    *termPage `json:"page,omitempty"`
}

type termPage struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

func (h glossaryHandlers) forPage(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	list, err := h.d.Glossary.ForPage(r.Context(), u, r.PathValue("id"))
	var on bool
	if err == nil {
		on, err = h.d.Glossary.Shown(r.Context(), u)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	terms := []pageTerm{}
	if on {
		for _, t := range list {
			p := pageTerm{ID: t.ID, Term: t.Term, Also: t.Spellings, Meaning: t.Meaning, Place: t.WorkspaceName}
			if t.PageID != "" {
				p.Page = &termPage{t.PageID, t.PageTitle}
			}
			terms = append(terms, p)
		}
	}
	body, err := json.Marshal(map[string]any{"on": on, "terms": terms})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	tag := fmt.Sprintf(`"%x"`, sha256.Sum256(body))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", tag)
	if strings.TrimPrefix(r.Header.Get("If-None-Match"), "W/") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}
