package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/glossary"
	"teampages/internal/i18n"
	"teampages/internal/live/form"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/paths"
)

const (
	pathsPath   = notify.PathsPath
	oldStep     = "s:"
	freshStep   = "p:"
	pagesToPick = 200
	pathBody    = 2 << 20
)

type pathHandlers struct{ pageHandlers }

func (h pathHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler, writeN func(int64, http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+pathsPath, read(h.list))
	mux.Handle("GET "+pathsPath+"/new", read(h.blank))
	mux.Handle("GET "+pathsPath+"/{pid}", read(h.show))
	mux.Handle("GET "+pathsPath+"/{pid}/edit", read(h.edit))
	mux.Handle("POST "+pathsPath, writeN(pathBody, h.create))
	mux.Handle("POST "+pathsPath+"/{pid}", writeN(pathBody, h.update))
	mux.Handle("POST "+pathsPath+"/{pid}/delete", write(h.remove))
	mux.Handle("POST "+pathsPath+"/{pid}/assign", write(h.assign))
	mux.Handle("POST "+pathsPath+"/{pid}/show", write(h.showEarlier))
	mux.Handle("POST "+pathsPath+"/{pid}/leads", write(h.leads))
	mux.Handle("POST "+pathsPath+"/{pid}/people/{uid}/remove", write(h.takeOff))
	mux.Handle("POST "+pathsPath+"/{pid}/steps/{sid}/read", write(h.tick))
	mux.Handle("POST "+pathsPath+"/{pid}/steps/{sid}/ask", write(h.ask))
}

type pathsView struct {
	List    []paths.Path
	Partial bool
	One     *pathOne
	Form    *pathForm
	Limits  pathLimits
}

type pathLimits struct{ Title, Note, Steps, People, Leads, Listed int }

type pathOne struct {
	paths.Path
	Members []paths.Person
	Groups  []pages.Group
	Assign  assignForm
	Error   string
	Asked   bool
	LeftOut int
	First   string
	Last    string
}

type assignForm struct {
	People, Groups []int64
	Due            string
	NoDue          bool
	LeftOut        int
	Blocked        []paths.Blocked
}

// Picked reports whether a member is chosen in the form.
func (f assignForm) Picked(id int64) bool { return slices.Contains(f.People, id) }

// PickedGroup reports whether a group is chosen in the form.
func (f assignForm) PickedGroup(id int64) bool { return slices.Contains(f.Groups, id) }

// IsLead reports whether a member is in charge now.
func (o *pathOne) IsLead(id int64) bool {
	return slices.ContainsFunc(o.Leads, func(p paths.Person) bool { return p.ID == id })
}

// On reports whether a member is on the path now.
func (o *pathOne) On(id int64) bool {
	return slices.ContainsFunc(o.People, func(p paths.Progress) bool { return p.ID == id })
}

type pathForm struct {
	ID, Title, Note string
	Version         int64
	Workspace       int64
	Places          []glossary.Place
	Rows            []pathRow
	Had             []string
	Pages           []pages.Page
	AddLink         string
	Error           string
	Status          int
}

type pathRow struct {
	Key, Title, Note string
	Open, Form, Quiz bool
	Shown, QuizShown bool
	First, Last      bool
	N                int
}

func (h pathHandlers) page(w http.ResponseWriter, r *http.Request, status int, title string, pv *pathsView) {
	v := h.data(r, "paths.title")
	if title != "" {
		v.Title = title
	}
	pv.Limits = pathLimits{paths.MaxTitle, paths.MaxNote, paths.MaxSteps, paths.MaxPeople, paths.MaxLeads, paths.MaxListed}
	v.Paths = pv
	w.Header().Set("Cache-Control", "no-store")
	render(w, "paths", "layout", status, v)
}

func (h pathHandlers) list(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if u.External {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	list, more, err := h.d.Paths.List(r.Context(), u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.page(w, r, http.StatusOK, "", &pathsView{List: list, Partial: more})
}

func (h pathHandlers) show(w http.ResponseWriter, r *http.Request) {
	h.showWith(w, r, http.StatusOK, assignForm{}, "")
}

func (h pathHandlers) showWith(w http.ResponseWriter, r *http.Request, status int, f assignForm, refused string) {
	u, _ := auth.UserFrom(r.Context())
	p, err := h.d.Paths.Get(r.Context(), u, r.PathValue("pid"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	one := &pathOne{Path: p, Assign: f, Error: refused, Asked: r.URL.Query().Get("asked") == "1", First: h.d.Paths.Today(), Last: h.d.Paths.LastDay()}
	one.LeftOut, _ = strconv.Atoi(r.URL.Query().Get("left_out"))
	if p.CanManage || p.CanLead {
		if one.Members, err = h.d.Paths.Members(r.Context(), u, p.WorkspaceID); err == nil {
			one.Groups, err = h.d.Pages.Groups(r.Context())
		}
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.page(w, r, status, p.Title, &pathsView{One: one})
}

func (h pathHandlers) editable(r *http.Request, u auth.User) (paths.Path, error) {
	p, err := h.d.Paths.Get(r.Context(), u, r.PathValue("pid"))
	if err == nil && !p.CanEdit {
		err = pages.ErrForbidden
	}
	return p, err
}

func (h pathHandlers) blank(w http.ResponseWriter, r *http.Request) {
	h.renderForm(w, r, &pathForm{Status: http.StatusOK})
}

func (h pathHandlers) edit(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	p, err := h.editable(r, u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f := &pathForm{ID: p.ID, Title: p.Title, Note: p.Note, Version: p.Version, Status: http.StatusOK}
	for _, s := range p.Steps {
		f.Rows, f.Had = append(f.Rows, stepRow(s)), append(f.Had, s.ID)
	}
	h.renderForm(w, r, f)
}

func stepRow(s paths.Step) pathRow {
	return pathRow{Key: oldStep + s.ID, Title: s.Title, Note: s.Note, Open: s.Open, Quiz: s.Quiz, Form: s.Quiz || s.Kind == form.Kind.Name}
}

func (h pathHandlers) renderForm(w http.ResponseWriter, r *http.Request, f *pathForm) {
	u, _ := auth.UserFrom(r.Context())
	if u.External {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	var err error
	if f.Pages, _, err = h.d.Pages.ListPart(r.Context(), u, pages.ListFilter{Tab: pages.TabAll}, pages.Part{Limit: pagesToPick}); err == nil && f.ID == "" {
		f.Places, err = h.d.Glossary.Places(r.Context(), u)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	for i := range f.Rows {
		f.Rows[i].N, f.Rows[i].First, f.Rows[i].Last = i, i == 0, i == len(f.Rows)-1
	}
	h.page(w, r, f.Status, "", &pathsView{Form: f})
}

func (h pathHandlers) posted(r *http.Request, u auth.User, p paths.Path) (*pathForm, error) {
	get := r.PostFormValue
	f := &pathForm{ID: p.ID, Title: get("title"), Note: get("note"), AddLink: strings.TrimSpace(get("add_link")), Had: r.PostForm["had"], Status: http.StatusOK}
	f.Version, _ = strconv.ParseInt(get("version"), 10, 64)
	var err error
	if f.Workspace, err = optionalID(r, "workspace"); err != nil {
		return nil, err
	}
	keys := r.PostForm["step"]
	if len(keys) > paths.MaxSteps+1 {
		return nil, pages.ErrInvalid
	}
	for _, key := range keys {
		row := pathRow{Key: key}
		if id, fresh := strings.CutPrefix(key, freshStep); fresh {
			page, err := h.d.Pages.Access(r.Context(), u.ID, id)
			if err != nil && !errors.Is(err, pages.ErrNotFound) {
				return nil, err
			}
			row.Title, row.Open, row.Form = page.Title, err == nil, page.LiveKind == form.Kind.Name
		} else {
			at := slices.IndexFunc(p.Steps, func(s paths.Step) bool { return oldStep+s.ID == key })
			if at < 0 {
				continue
			}
			row = stepRow(p.Steps[at])
		}
		if note, shown := r.PostForm["note_"+key]; shown {
			row.Note, row.Shown = note[0], true
		}
		if slices.Contains(r.PostForm["quiz_box"], key) {
			row.Quiz, row.QuizShown = slices.Contains(r.PostForm["quiz"], key), true
		}
		f.Rows = append(f.Rows, row)
	}
	return f, nil
}

func (f *pathForm) steps() []paths.StepInput {
	out := []paths.StepInput{}
	for _, row := range f.Rows {
		var in paths.StepInput
		if id, fresh := strings.CutPrefix(row.Key, freshStep); fresh {
			in.PageID = id
		} else {
			in.ID = strings.TrimPrefix(row.Key, oldStep)
		}
		if row.Shown {
			in.Note = &row.Note
		}
		if row.QuizShown {
			in.Quiz = &row.Quiz
		}
		out = append(out, in)
	}
	return out
}

func (h pathHandlers) arrange(r *http.Request, u auth.User, f *pathForm, what string) error {
	what, at, _ := strings.Cut(what, ":")
	n, err := strconv.Atoi(at)
	in := err == nil && n >= 0 && n < len(f.Rows)
	switch {
	case what == "up" && in && n > 0:
		f.Rows[n], f.Rows[n-1] = f.Rows[n-1], f.Rows[n]
	case what == "down" && in && n < len(f.Rows)-1:
		f.Rows[n], f.Rows[n+1] = f.Rows[n+1], f.Rows[n]
	case what == "remove" && in:
		f.Rows = slices.Delete(f.Rows, n, n+1)
	case what == "add":
		return h.addStep(r, u, f)
	}
	return nil
}

func (h pathHandlers) addStep(r *http.Request, u auth.User, f *pathForm) error {
	id := r.PostFormValue("add")
	if f.AddLink != "" {
		id = f.AddLink
		if linked := pages.RefIDs(f.AddLink); len(linked) == 1 {
			id = linked[0]
		}
	}
	page, err := h.d.Pages.Access(r.Context(), u.ID, id)
	switch {
	case errors.Is(err, pages.ErrNotFound):
		return i18n.Wrap(pages.ErrInvalid, "bạn chưa mở được trang này")
	case err != nil:
		return err
	case len(f.Rows) >= paths.MaxSteps:
		return i18n.Wrap(pages.ErrInvalid, "mỗi lộ trình có tối đa {0} bước", paths.MaxSteps)
	}
	f.Rows = append(f.Rows, pathRow{Key: freshStep + page.ID, Title: page.Title, Open: true, Form: page.LiveKind == form.Kind.Name})
	f.AddLink = ""
	return nil
}

func (h pathHandlers) create(w http.ResponseWriter, r *http.Request) {
	h.save(w, r, paths.Path{}, func(u auth.User, f *pathForm) (paths.Path, error) {
		return h.d.Paths.Create(r.Context(), u, paths.Input{Title: f.Title, Note: f.Note, Workspace: f.Workspace, Steps: f.steps()})
	})
}

func (h pathHandlers) update(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	p, err := h.editable(r, u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.save(w, r, p, func(u auth.User, f *pathForm) (paths.Path, error) {
		return h.d.Paths.Update(r.Context(), u, p.ID, paths.Patch{Title: &f.Title, Note: &f.Note, Steps: f.steps(), Version: &f.Version})
	})
}

func (h pathHandlers) save(w http.ResponseWriter, r *http.Request, p paths.Path, write func(auth.User, *pathForm) (paths.Path, error)) {
	u, _ := auth.UserFrom(r.Context())
	f, err := h.posted(r, u, p)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if do := r.PostFormValue("do"); do != "" {
		err = h.arrange(r, u, f, do)
	} else if p, err = write(u, f); err == nil {
		http.Redirect(w, r, p.Path(), http.StatusSeeOther)
		return
	}
	switch {
	case errors.Is(err, paths.ErrStale):
		f.Status, f.Error = http.StatusConflict, i18n.T(reqLang(r), "paths.changed")
		if now, err := h.editable(r, u); err == nil {
			f.Version = now.Version
			for _, x := range now.Steps {
				if !slices.Contains(f.Had, x.ID) {
					f.Rows, f.Had = append(f.Rows, stepRow(x)), append(f.Had, x.ID)
				}
			}
		}
	case errors.Is(err, pages.ErrInvalid):
		f.Status, f.Error = http.StatusBadRequest, invalidText(r, err)
	case err != nil:
		h.fail(w, r, err)
		return
	}
	h.renderForm(w, r, f)
}

func (h pathHandlers) assign(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f := assignForm{Due: strings.TrimSpace(r.PostFormValue("due")), NoDue: r.PostFormValue("no_due") == "1"}
	var err error
	if f.People, err = postedIDs(r.PostForm["people"]); err == nil {
		f.Groups, err = postedIDs(r.PostForm["groups"])
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	got, err := h.d.Paths.Assign(r.Context(), u, r.PathValue("pid"), paths.AssignInput{People: f.People, Groups: f.Groups, Due: f.Due, NoDue: f.NoDue, Confirm: r.PostFormValue("confirm") == "1"})
	switch {
	case err == nil && !got.Done:
		f.Blocked, f.LeftOut = got.Blocked, got.LeftOut
		h.showWith(w, r, http.StatusConflict, f, "")
	case errors.Is(err, pages.ErrInvalid):
		h.showWith(w, r, http.StatusBadRequest, f, invalidText(r, err))
	case err == nil && got.LeftOut > 0:
		http.Redirect(w, r, paths.PathOf(r.PathValue("pid"))+"?left_out="+strconv.Itoa(got.LeftOut), http.StatusSeeOther)
	default:
		h.back(w, r, err)
	}
}

func (h pathHandlers) showEarlier(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	version, err := strconv.ParseInt(r.PostFormValue("version"), 10, 64)
	if err == nil {
		err = h.d.Paths.ShowEarlier(r.Context(), u, r.PathValue("pid"), version, r.PostForm["step"])
	} else {
		err = pages.ErrInvalid
	}
	if errors.Is(err, paths.ErrStale) {
		h.showWith(w, r, http.StatusConflict, assignForm{}, i18n.Phrase(reqLang(r), "lộ trình vừa được thay đổi, hãy đọc lại rồi thử lần nữa"))
		return
	}
	h.back(w, r, err)
}

func (h pathHandlers) back(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, pages.ErrInvalid) && r.Header.Get("HX-Request") != "true":
		h.showWith(w, r, http.StatusBadRequest, assignForm{}, invalidText(r, err))
	case err != nil:
		h.fail(w, r, err)
	default:
		http.Redirect(w, r, paths.PathOf(r.PathValue("pid")), http.StatusSeeOther)
	}
}

func (h pathHandlers) leads(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	people, err := postedIDs(r.PostForm["people"])
	if err == nil {
		err = h.d.Paths.SetLeads(r.Context(), u, r.PathValue("pid"), people)
	}
	h.back(w, r, err)
}

func (h pathHandlers) takeOff(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	who, err := strconv.ParseInt(r.PathValue("uid"), 10, 64)
	if err != nil {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	h.back(w, r, h.d.Paths.Remove(r.Context(), u, r.PathValue("pid"), who))
}

func (h pathHandlers) remove(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Paths.Delete(r.Context(), u, r.PathValue("pid")); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, pathsPath, http.StatusSeeOther)
}

func (h pathHandlers) ask(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Paths.AskAccess(r.Context(), u, r.PathValue("pid"), r.PathValue("sid")); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, paths.PathOf(r.PathValue("pid"))+"?asked=1", http.StatusSeeOther)
}

func (h pathHandlers) tick(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	id := r.PathValue("pid")
	page, err := h.d.Paths.Tick(r.Context(), v.User, id, r.PathValue("sid"), r.PostFormValue("read") == "1")
	if err != nil || r.PostFormValue("from") != "page" {
		h.back(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") != "true" {
		http.Redirect(w, r, stepURL(page, id), http.StatusSeeOther)
		return
	}
	if v.PathBar, err = h.d.Paths.OnPage(r.Context(), v.User, page, id); err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "view", "path-bar", http.StatusOK, v)
}

type pathTick struct {
	paths.Step
	Action, CSRF string
	Bar          bool
}

// BarTick is the button of the bar on a page.
func (v viewData) BarTick() pathTick {
	return pathTick{v.PathBar.Step, v.PathBar.Path.Path() + "/steps/" + v.PathBar.Step.ID, v.CSRF, true}
}

// StepTick is the button of a step in the list.
func (v viewData) StepTick(s paths.Step) pathTick {
	return pathTick{s, v.Paths.One.Path.Path() + "/steps/" + s.ID, v.CSRF, false}
}

func stepURL(page, path string) string {
	return "/a/" + page + "?" + url.Values{"path": {path}}.Encode()
}

func (h pageHandlers) loadPathBar(r *http.Request, v *viewData) (err error) {
	if h.d.Paths == nil || v.Page.DeletedAt != nil || r.URL.Query().Get("v") != "" {
		return nil
	}
	v.PathBar, err = h.d.Paths.OnPage(r.Context(), v.User, v.Page.ID, r.URL.Query().Get("path"))
	return err
}
