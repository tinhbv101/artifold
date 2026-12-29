package web

import (
	"cmp"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/glossary"
	"teampages/internal/goals"
	"teampages/internal/i18n"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

const (
	fromCell  = "cell"
	fromSum   = goals.Sum
	fromCount = goals.Count
	fromDone  = "done"

	teamOnly = "team"

	chartWidth  = 300
	chartHeight = 60
	chartEdge   = 4
)

type goalHandlers struct{ pageHandlers }

func (h goalHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	const one, result = goals.Path + "/{gid}", goals.Path + "/{gid}/results/{kid}"
	mux.Handle("GET "+goals.Path, read(h.list))
	mux.Handle("GET "+goals.Path+"/new", read(h.blank))
	mux.Handle("GET "+one, read(h.show))
	mux.Handle("GET "+one+"/edit", read(h.edit))
	mux.Handle("GET "+one+"/results/new", read(h.blankResult))
	mux.Handle("GET "+result, read(h.editResult))
	mux.Handle("GET "+result+"/source", read(h.editSource))
	mux.Handle("POST "+goals.Path, write(h.create))
	mux.Handle("POST "+goals.Path+"/reminder", write(h.userAction(h.remind)))
	mux.Handle("POST "+one, write(h.update))
	mux.Handle("POST "+one+"/delete", write(h.userAction(h.remove)))
	mux.Handle("POST "+one+"/reopen", write(h.goalAction(h.reopen)))
	mux.Handle("POST "+one+"/checkins", write(h.goalAction(h.checkIn)))
	mux.Handle("POST "+one+"/results", write(h.saveResult))
	mux.Handle("POST "+result, write(h.saveResult))
	mux.Handle("POST "+result+"/value", write(h.goalAction(h.setValue)))
	mux.Handle("POST "+result+"/delete", write(h.goalAction(h.removeResult)))
	mux.Handle("POST "+result+"/source", write(h.bind))
	mux.Handle("POST "+result+"/unbind", write(h.goalAction(h.unbind)))
}

type goalLink struct{ URL, Label string }

type goalChart struct {
	Line       string
	Target     float64
	X, Y       float64
	Text       string
	Start, End string
}

type goalResultRow struct {
	goals.Result
	Path, CSRF                string
	Now, From, To, Typed, Src string
	ReadOn                    string
	Progress                  int
	Chart                     *goalChart
	Editable, Bindable, Ended bool
}

type goalRow struct {
	goals.Goal
	Period string
	Rows   []goalResultRow
	Full   bool
}

type goalView struct {
	List      []goalRow
	Goal      *goalRow
	Period    string
	Quarter   string
	Prev      goalLink
	Next      goalLink
	Partial   bool
	Most      int
	Workspace string
	Mine      bool
	Reminder  bool
	Places    []glossary.Place
	Statuses  []string
	MaxNote   int
	Form      *goalForm
	Result    *goalResultForm
	Source    *goalSourceForm
}

type goalForm struct {
	ID                  string
	Version             int64
	Title, Note         string
	Quarter, Period     string
	Workspace, Owner    int64
	Quarters            []goalLink
	Members             []goals.Person
	Places              []glossary.Place
	Result              *goalResultForm
	MaxTitle, MaxNote   int
	Error, Now, Ask     string
	Confirm, Back, Post string
}

type goalResultForm struct {
	Title, Unit, Start, Target, Value string
	Was                               string
	Bound, Saved, Fixed               bool
	MaxTitle, MaxUnit                 int
	Error, Back, Post                 string
}

type goalSourceForm struct {
	Title, Page, From, Cell string
	Column, View            string
	Error, Ask, Confirm     string
	Back, Post              string
}

func periodText(lang, quarter string) string {
	year, n, _ := strings.Cut(quarter, "-Q")
	return i18n.T(lang, "goals.quarter_0_1", n, year)
}

func goalLine(first, last string, start, target float64, points []goals.Point) goalChart {
	low, high := min(start, target), max(start, target)
	for _, p := range points {
		low, high = min(low, p.Value), max(high, p.Value)
	}
	y := func(v float64) float64 {
		return chartHeight - chartEdge - (v-low)/(high-low)*(chartHeight-2*chartEdge)
	}
	day := func(s string) float64 {
		t, _ := time.Parse(time.DateOnly, s)
		return float64(t.Unix())
	}
	out := goalChart{Target: y(target)}
	spots := make([]string, len(points))
	for i, p := range points {
		out.X, out.Y = chartEdge+(day(p.Day)-day(first))/(day(last)-day(first))*(chartWidth-2*chartEdge), y(p.Value)
		spots[i] = fmt.Sprintf("%.4g,%.4g", out.X, out.Y)
	}
	out.Line = strings.Join(spots, " ")
	return out
}

func resultRow(lang, csrf string, g goals.Goal, r goals.Result) goalResultRow {
	unit := func(v float64) string {
		return strings.TrimSpace(goals.Number(lang, v) + " " + r.Unit)
	}
	row := goalResultRow{Result: r, Path: g.Path() + "/results/" + r.ID, CSRF: csrf, From: unit(r.Start), To: unit(r.Target), Editable: g.CanEdit, Bindable: g.CanEdit && !g.Past, Ended: g.Past && r.Value == nil}
	if !r.ReadAt.IsZero() {
		row.ReadOn = dateText(lang, dayLayouts)(r.ReadAt.In(pages.LinkZone).Format(time.DateOnly))
	}
	if r.Value != nil {
		row.Now, row.Typed = unit(*r.Value), goals.Number(lang, *r.Value)
	}
	if p := r.Percent(); p != nil {
		row.Progress = *p
	}
	if r.PageID != "" {
		row.Src = r.Place.Text(lang)
	}
	if first, last, ok := goals.Days(g.Quarter); ok && len(r.Points) > 0 {
		c := goalLine(first, last, r.Start, r.Target, r.Points)
		day := dateText(lang, dayLayouts)
		a, z := r.Points[0], r.Points[len(r.Points)-1]
		c.Text = i18n.T(lang, "goals.chart_0_1_2_3", unit(a.Value), day(a.Day), unit(z.Value), day(z.Day))
		c.Start, c.End = day(first), day(last)
		row.Chart = &c
	}
	return row
}

func rowOf(lang, csrf string, g goals.Goal) goalRow {
	out := goalRow{Goal: g, Period: periodText(lang, g.Quarter), Full: len(g.Results) >= goals.MaxResults}
	for _, r := range g.Results {
		out.Rows = append(out.Rows, resultRow(lang, csrf, g, r))
	}
	return out
}

func (h goalHandlers) render(w http.ResponseWriter, status int, v viewData, o *goalView) {
	v.Goals = o
	w.Header().Set("Cache-Control", "no-store")
	render(w, "goals", "layout", status, v)
}

func (h goalHandlers) list(w http.ResponseWriter, r *http.Request) {
	v, in := h.data(r, "goals.title"), r.URL.Query()
	o := &goalView{Workspace: in.Get("workspace"), Mine: in.Get("mine") == "1", Most: goals.MaxListed}
	q := goals.Query{Quarter: in.Get("quarter"), Mine: o.Mine, Team: o.Workspace == teamOnly}
	if o.Workspace != "" && !q.Team {
		var err error
		if q.Workspace, err = strconv.ParseInt(o.Workspace, 10, 64); err != nil {
			h.fail(w, r, pages.ErrNotFound)
			return
		}
	}
	l, err := h.d.Goals.List(r.Context(), v.User, q)
	if err == nil {
		o.Places, err = h.d.Glossary.Places(r.Context(), v.User)
	}
	if err == nil {
		o.Reminder, err = h.d.Goals.Reminder(r.Context(), v.User)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	link := func(quarter string) goalLink {
		if _, _, ok := goals.Days(quarter); !ok {
			return goalLink{}
		}
		in.Set("quarter", quarter)
		return goalLink{goals.Path + "?" + in.Encode(), periodText(v.Lang, quarter)}
	}
	o.Quarter, o.Period, o.Partial = l.Quarter, periodText(v.Lang, l.Quarter), l.Partial
	o.Prev, o.Next = link(goals.Shift(l.Quarter, -1)), link(goals.Shift(l.Quarter, 1))
	for _, g := range l.Goals {
		o.List = append(o.List, rowOf(v.Lang, v.CSRF, g))
	}
	h.render(w, http.StatusOK, v, o)
}

func (h goalHandlers) show(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "goals.title")
	g, err := h.d.Goals.Get(r.Context(), v.User, r.PathValue("gid"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	row := rowOf(v.Lang, v.CSRF, g)
	v.Title = g.Title
	h.render(w, http.StatusOK, v, &goalView{Goal: &row, Statuses: goals.Statuses, MaxNote: goals.MaxNote})
}

func (h goalHandlers) editable(r *http.Request) (goals.Goal, error) {
	u, _ := auth.UserFrom(r.Context())
	g, err := h.d.Goals.Get(r.Context(), u, r.PathValue("gid"))
	if err == nil && !g.CanEdit {
		err = pages.ErrForbidden
	}
	return g, err
}

func (h goalHandlers) result(r *http.Request) (goals.Goal, goals.Result, error) {
	g, err := h.editable(r)
	if err != nil {
		return g, goals.Result{}, err
	}
	i := slices.IndexFunc(g.Results, func(x goals.Result) bool { return x.ID == r.PathValue("kid") })
	if i < 0 {
		return g, goals.Result{}, pages.ErrNotFound
	}
	return g, g.Results[i], nil
}

func (h goalHandlers) blank(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	h.renderForm(w, r, http.StatusOK, &goalForm{Owner: u.ID, Quarter: h.d.Goals.Quarter(), Result: &goalResultForm{Start: "0"}}, goals.Person{})
}

func (h goalHandlers) edit(w http.ResponseWriter, r *http.Request) {
	g, err := h.editable(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.renderForm(w, r, http.StatusOK, &goalForm{ID: g.ID, Version: g.Version, Title: g.Title, Note: g.Note, Quarter: g.Quarter, Workspace: g.WorkspaceID, Owner: g.Owner.ID}, g.Owner)
}

func (h goalHandlers) renderForm(w http.ResponseWriter, r *http.Request, status int, f *goalForm, owner goals.Person) {
	title := "goals.new"
	f.Back, f.Post = goals.Path, goals.Path
	if f.ID != "" {
		title, f.Back, f.Post = "goals.edit", goals.Path+"/"+f.ID, goals.Path+"/"+f.ID
	}
	v := h.data(r, title)
	var err error
	if f.Members, err = h.d.Goals.People(r.Context(), v.User); err == nil {
		f.Places, err = h.d.Glossary.Places(r.Context(), v.User)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !slices.ContainsFunc(f.Members, func(p goals.Person) bool { return p.ID == owner.ID }) && f.ID != "" {
		f.Members = append([]goals.Person{owner}, f.Members...)
	}
	for i, q := 0, h.d.Goals.Quarter(); i <= goals.MaxAhead; i++ {
		f.Quarters = append(f.Quarters, goalLink{goals.Shift(q, i), periodText(v.Lang, goals.Shift(q, i))})
	}
	f.Period, f.MaxTitle, f.MaxNote = periodText(v.Lang, f.Quarter), goals.MaxTitle, goals.MaxNote
	if f.Result != nil {
		f.Result.MaxTitle, f.Result.MaxUnit = goals.MaxTitle, goals.MaxUnit
	}
	h.render(w, status, v, &goalView{Form: f})
}

func typedResult(r *http.Request) *goalResultForm {
	get := r.PostFormValue
	return &goalResultForm{Title: get("result"), Unit: get("unit"), Start: get("start"), Target: get("target"), Value: get("value"), Was: get("was")}
}

// formLang is the language a goal form was shown in, which its numbers are written in.
func formLang(r *http.Request) string {
	if lang := r.PostFormValue("lang"); lang != "" {
		return i18n.Normalize(lang)
	}
	return reqLang(r)
}

func (f *goalResultForm) input(lang string) (in goals.ResultInput, err error) {
	in.Title, in.Unit = f.Title, f.Unit
	if in.Start, err = goals.ParseNumber(lang, cmp.Or(f.Start, "0")); err != nil {
		return in, err
	}
	if in.Target, err = goals.ParseNumber(lang, f.Target); err != nil || strings.TrimSpace(f.Value) == "" {
		return in, err
	}
	v, err := goals.ParseNumber(lang, f.Value)
	in.Value = &v
	return in, err
}

func typedGoal(r *http.Request) (f *goalForm, err error) {
	get := r.PostFormValue
	f = &goalForm{ID: r.PathValue("gid"), Title: get("title"), Note: get("note"), Quarter: get("quarter"), Confirm: get("confirm")}
	f.Version, _ = strconv.ParseInt(get("version"), 10, 64)
	if f.Workspace, err = optionalID(r, "workspace"); err == nil {
		f.Owner, err = optionalID(r, "owner")
	}
	return f, err
}

func (h goalHandlers) create(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, err := typedGoal(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f.Quarter, f.Result = cmp.Or(f.Quarter, h.d.Goals.Quarter()), typedResult(r)
	first, err := f.Result.input(formLang(r))
	var g goals.Goal
	if err == nil {
		g, err = h.d.Goals.Create(r.Context(), u, goals.Input{Title: f.Title, Note: f.Note, Quarter: f.Quarter, Workspace: f.Workspace, Owner: f.Owner, Results: []goals.ResultInput{first}})
	}
	h.saved(w, r, f, goals.Goal{}, g, err)
}

func (h goalHandlers) update(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, err := typedGoal(r)
	var now goals.Goal
	if err == nil {
		now, err = h.editable(r)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f.Quarter = now.Quarter
	in := goals.Patch{Title: &f.Title, Note: &f.Note, Version: &f.Version, Confirm: f.Confirm}
	if f.Workspace != now.WorkspaceID {
		in.Workspace = &f.Workspace
	}
	if f.Owner != now.Owner.ID && f.Owner != 0 {
		in.Owner = &f.Owner
	}
	g, err := h.d.Goals.Update(r.Context(), u, f.ID, in)
	h.saved(w, r, f, now, g, err)
}

func (h goalHandlers) saved(w http.ResponseWriter, r *http.Request, f *goalForm, now, g goals.Goal, err error) {
	var ask *goals.AskError
	status := http.StatusConflict
	switch {
	case err == nil:
		http.Redirect(w, r, g.Path(), http.StatusSeeOther)
		return
	case errors.As(err, &ask):
		f.Ask, f.Confirm = ask.Text(reqLang(r)), ask.Hash
	case errors.Is(err, goals.ErrStale):
		f.Version, f.Now = now.Version, now.Title
	case errors.Is(err, pages.ErrInvalid):
		status, f.Error = http.StatusBadRequest, invalidText(r, err)
	default:
		h.fail(w, r, err)
		return
	}
	h.renderForm(w, r, status, f, now.Owner)
}

func (h goalHandlers) blankResult(w http.ResponseWriter, r *http.Request) {
	g, err := h.editable(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.renderResult(w, r, http.StatusOK, g, &goalResultForm{Start: "0"})
}

func formOfResult(lang string, x goals.Result) *goalResultForm {
	f := &goalResultForm{Title: x.Title, Unit: x.Unit, Start: goals.Number(lang, x.Start), Target: goals.Number(lang, x.Target), Bound: x.Bound}
	if x.Value != nil && !x.Bound {
		f.Value = goals.Number(lang, *x.Value)
		f.Was = f.Value
	}
	return f
}

func (h goalHandlers) editResult(w http.ResponseWriter, r *http.Request) {
	g, x, err := h.result(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.renderResult(w, r, http.StatusOK, g, formOfResult(reqLang(r), x))
}

func (h goalHandlers) renderResult(w http.ResponseWriter, r *http.Request, status int, g goals.Goal, f *goalResultForm) {
	title, id := "goals.new_result", r.PathValue("kid")
	f.Fixed = g.Past
	f.Back, f.Post, f.MaxTitle, f.MaxUnit = g.Path(), g.Path()+"/results", goals.MaxTitle, goals.MaxUnit
	if id != "" {
		title, f.Saved, f.Post = "goals.edit_result", true, f.Post+"/"+id
	}
	h.render(w, status, h.data(r, title), &goalView{Result: f})
}

func (h goalHandlers) saveResult(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	f, id := typedResult(r), r.PathValue("kid")
	g, err := h.editable(r)
	var x goals.Result
	if err == nil && id != "" {
		if g, x, err = h.result(r); x.Bound {
			f.Bound, f.Value = true, ""
		}
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	in, err := f.input(formLang(r))
	switch {
	case err != nil || id == "":
	case f.Value == f.Was:
		in.Value = nil
	case in.Value == nil && !x.Bound:
		_, err = goals.ParseNumber(formLang(r), f.Value)
	}
	if err == nil && id == "" {
		_, err = h.d.Goals.AddResult(r.Context(), u, g.ID, in)
	} else if err == nil {
		_, err = h.d.Goals.SetResult(r.Context(), u, g.ID, id, goals.ResultPatch{Title: &in.Title, Unit: &in.Unit, Start: &in.Start, Target: &in.Target, Value: in.Value})
	}
	if errors.Is(err, pages.ErrInvalid) {
		f.Error = invalidText(r, err)
		h.renderResult(w, r, http.StatusBadRequest, g, f)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, g.Path(), http.StatusSeeOther)
}

func (h goalHandlers) editSource(w http.ResponseWriter, r *http.Request) {
	g, x, err := h.result(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f := &goalSourceForm{From: fromCell}
	if x.PageID != "" {
		f.Page, f.Cell, f.Column, f.View = h.d.Cfg.AppOrigin+"/a/"+x.PageID, x.Place.Address(), x.Place.ColumnName, x.Place.ViewName
		switch x.Place.Kind {
		case sheet.Kind.Name:
		case tasks.Kind.Name:
			f.From = fromDone
		default:
			f.From = x.Place.Agg
		}
	}
	h.renderSource(w, r, http.StatusOK, g, x, f)
}

func (h goalHandlers) renderSource(w http.ResponseWriter, r *http.Request, status int, g goals.Goal, x goals.Result, f *goalSourceForm) {
	f.Title, f.Back, f.Post = x.Title, g.Path(), g.Path()+"/results/"+x.ID+"/source"
	h.render(w, status, h.data(r, "goals.take_from_page"), &goalView{Source: f})
}

func (h goalHandlers) bind(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	g, x, err := h.result(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	get := r.PostFormValue
	f := &goalSourceForm{Page: get("page"), From: get("from"), Cell: get("cell"), Column: get("column"), View: get("view")}
	src := goals.Source{Page: pageRef(f.Page)}
	switch f.From {
	case fromCell:
		src.Cell = f.Cell
	case fromSum:
		src.Agg, src.Column, src.View = goals.Sum, f.Column, f.View
	case fromCount:
		src.Agg, src.View = goals.Count, f.View
	}
	_, err = h.d.Goals.Bind(r.Context(), u, g.ID, x.ID, src, get("confirm"))
	var ask *goals.AskError
	switch {
	case err == nil:
		http.Redirect(w, r, g.Path(), http.StatusSeeOther)
	case errors.As(err, &ask):
		f.Ask, f.Confirm = ask.Text(reqLang(r)), ask.Hash
		h.renderSource(w, r, http.StatusConflict, g, x, f)
	case errors.Is(err, pages.ErrInvalid):
		f.Error = invalidText(r, err)
		h.renderSource(w, r, http.StatusBadRequest, g, x, f)
	default:
		h.fail(w, r, err)
	}
}

func (h goalHandlers) goalAction(do func(r *http.Request, u auth.User, goal, result string) error) http.HandlerFunc {
	return h.userAction(func(r *http.Request, u auth.User) (string, error) {
		id := r.PathValue("gid")
		return goals.Path + "/" + url.PathEscape(id), do(r, u, id, r.PathValue("kid"))
	})
}

func (r goalResultRow) Broken() bool {
	switch r.State {
	case goals.CellGone, goals.ColumnGone, goals.ViewGone, goals.FilterGone, goals.Unreadable:
		return true
	}
	return false
}

func (h goalHandlers) reopen(r *http.Request, u auth.User, goal, _ string) error {
	_, err := h.d.Goals.Reopen(r.Context(), u, goal, "")
	if ask := (*goals.AskError)(nil); errors.As(err, &ask) {
		_, err = h.d.Goals.Reopen(r.Context(), u, goal, ask.Hash)
	}
	return err
}

func (h goalHandlers) checkIn(r *http.Request, u auth.User, goal, _ string) error {
	_, err := h.d.Goals.CheckIn(r.Context(), u, goal, r.PostFormValue("status"), r.PostFormValue("note"))
	return err
}

func (h goalHandlers) setValue(r *http.Request, u auth.User, goal, result string) error {
	v, err := goals.ParseNumber(formLang(r), r.PostFormValue("value"))
	if err == nil {
		_, err = h.d.Goals.SetResult(r.Context(), u, goal, result, goals.ResultPatch{Value: &v})
	}
	return err
}

func (h goalHandlers) removeResult(r *http.Request, u auth.User, goal, result string) error {
	return h.d.Goals.DeleteResult(r.Context(), u, goal, result)
}

func (h goalHandlers) unbind(r *http.Request, u auth.User, goal, result string) error {
	_, err := h.d.Goals.Unbind(r.Context(), u, goal, result)
	return err
}

func (h goalHandlers) remove(r *http.Request, u auth.User) (string, error) {
	return goals.Path, h.d.Goals.Delete(r.Context(), u, r.PathValue("gid"))
}

func (h goalHandlers) remind(r *http.Request, u auth.User) (string, error) {
	return goals.Path, h.d.Goals.SetReminder(r.Context(), u, r.PostFormValue("on") == "1")
}
