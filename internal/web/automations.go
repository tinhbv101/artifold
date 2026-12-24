package web

import (
	"errors"
	"html/template"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/channels"
	"teampages/internal/pages"
	"teampages/internal/webhooks"
)

var autosTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).Funcs(template.FuncMap{
		"inc": func(i int) int { return i + 1 },
		"slots": func(n int) []int {
			s := make([]int, n)
			for i := range s {
				s[i] = i
			}
			return s
		},
	}).ParseFS(templateFS, "templates/automations.html"))
})

const (
	actionSlots    = 3
	conditionSlots = 2
)

type autoView struct {
	viewData
	Rules      []automations.Rule
	Rule       automations.Rule
	Editing    bool
	Runs       []automations.Run
	Pages      []pages.Page
	Targets    []pages.Page
	Workspaces []pages.Workspace
	Channels   []channels.Channel
	Hooks      []webhooks.Outgoing
	Triggers   []automations.Option
	Actions    []automations.Option
	Fields     []string
	Weekdays   []string
	Emails     map[int64]string
	Error      string
}

func (v autoView) Action(i int) automations.Action {
	if i < len(v.Rule.Actions) {
		return v.Rule.Actions[i]
	}
	return automations.Action{}
}

func (v autoView) Condition(i int) automations.Condition {
	if i < len(v.Rule.Conditions) {
		return v.Rule.Conditions[i]
	}
	return automations.Condition{}
}

func (v autoView) UserEmails(ids []int64) string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, v.Emails[id])
	}
	return strings.Join(out, ", ")
}

func (v autoView) Cells(cs []automations.Cell) string {
	out := make([]string, 0, len(cs))
	for _, c := range cs {
		out = append(out, c.Col+" = "+c.Value)
	}
	return strings.Join(out, "\n")
}

type autoHandlers struct {
	pageHandlers
}

func (h autoHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /automations", read(h.list))
	mux.Handle("POST /automations", write(h.create))
	mux.Handle("GET /automations/{rid}", read(h.edit))
	mux.Handle("POST /automations/{rid}", write(h.update))
	mux.Handle("POST /automations/{rid}/toggle", write(h.toggle))
	mux.Handle("POST /automations/{rid}/delete", write(h.remove))
}

func (h autoHandlers) view(r *http.Request) (autoView, error) {
	v := autoView{viewData: h.data(r, "common.automations"), Triggers: automations.Triggers, Actions: automations.Actions, Fields: automations.Fields,
		Weekdays: []string{"Chủ nhật", "Thứ hai", "Thứ ba", "Thứ tư", "Thứ năm", "Thứ sáu", "Thứ bảy"}, Emails: map[int64]string{}}
	v.AssetVersion = assetVersion
	ctx, u := r.Context(), v.User
	var err error
	if v.Rules, err = h.d.Automations.List(ctx, u.ID); err != nil {
		return v, err
	}
	if v.Pages, err = h.d.Pages.List(ctx, u, pages.ListFilter{Tab: pages.TabAll}); err != nil {
		return v, err
	}
	v.Targets = slices.DeleteFunc(slices.Clone(v.Pages), func(p pages.Page) bool {
		return p.MyRole < pages.RoleEdit || (p.LiveKind != "tasks" && p.LiveKind != "sheet")
	})
	if v.Workspaces, err = h.d.Pages.Workspaces(ctx, u); err != nil {
		return v, err
	}
	if h.d.Channels != nil {
		all, err := h.d.Channels.List(ctx)
		if err != nil {
			return v, err
		}
		v.Channels = slices.DeleteFunc(all, func(c channels.Channel) bool {
			return c.WorkspaceID != 0 && !slices.ContainsFunc(v.Workspaces, func(w pages.Workspace) bool { return w.ID == c.WorkspaceID })
		})
	}
	if h.d.Webhooks != nil {
		if v.Hooks, err = h.d.Webhooks.ListOutgoing(ctx, u.ID); err != nil {
			return v, err
		}
	}
	return v, nil
}

func (h autoHandlers) render(w http.ResponseWriter, status int, v autoView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := autosTmpl.For(v.Lang).ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render automations: %v", err)
	}
}

func (h autoHandlers) list(w http.ResponseWriter, r *http.Request) {
	v, err := h.view(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Rule = automations.Rule{Trigger: automations.Trigger{At: "09:00", Every: "daily"}}
	h.render(w, http.StatusOK, v)
}

func ruleParam(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		return 0, pages.ErrNotFound
	}
	return id, nil
}

func (h autoHandlers) edit(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := ruleParam(r)
	var rule automations.Rule
	if err == nil {
		rule, err = h.d.Automations.Get(r.Context(), u.ID, id)
	}
	var v autoView
	if err == nil {
		v, err = h.view(r)
	}
	if err == nil {
		v.Runs, err = h.d.Automations.Runs(r.Context(), u.ID, id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Rule, v.Editing = rule, true
	for _, a := range rule.Actions {
		for _, uid := range a.Users {
			if p, err := h.d.Auth.UserByID(r.Context(), uid); err == nil {
				v.Emails[uid] = p.Email
			}
		}
	}
	h.render(w, http.StatusOK, v)
}

func (h autoHandlers) parse(r *http.Request) (automations.Rule, error) {
	f := r.PostFormValue
	rule := automations.Rule{Name: f("name")}
	kind, id, _ := strings.Cut(f("scope"), ":")
	if kind == "ws" {
		rule.WorkspaceID, _ = strconv.ParseInt(id, 10, 64)
	} else {
		rule.PageID = pageRef(id)
	}
	weekday, _ := strconv.Atoi(f("weekday"))
	rule.Trigger = automations.Trigger{Type: f("trigger"), Keyword: f("keyword"), Every: f("every"), Weekday: weekday, At: f("at")}
	for i := range conditionSlots {
		p := "c" + strconv.Itoa(i) + "_"
		if field := f(p + "field"); field != "" {
			rule.Conditions = append(rule.Conditions, automations.Condition{Field: field, Op: f(p + "op"), Value: f(p + "value")})
		}
	}
	for i := range actionSlots {
		p := "a" + strconv.Itoa(i) + "_"
		if f(p+"type") == "" {
			continue
		}
		a := automations.Action{Type: f(p + "type"), PageID: pageRef(f(p + "page")), Column: f(p + "column"), Card: f(p + "card"),
			Title: f(p + "title"), Text: f(p + "text"), Tab: f(p + "tab")}
		a.ChannelID, _ = strconv.ParseInt(f(p+"channel"), 10, 64)
		a.WebhookID, _ = strconv.ParseInt(f(p+"webhook"), 10, 64)
		for _, email := range strings.FieldsFunc(f(p+"users"), func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\n' }) {
			u, err := h.d.Auth.UserByEmail(r.Context(), email)
			if err != nil {
				return rule, invalidForm("không có thành viên {0}", email)
			}
			a.Users = append(a.Users, u.ID)
		}
		for _, line := range strings.Split(f(p+"cells"), "\n") {
			col, val, ok := strings.Cut(line, "=")
			if ok {
				a.Cells = append(a.Cells, automations.Cell{Col: strings.ToUpper(strings.TrimSpace(col)), Value: strings.TrimSpace(val)})
			}
		}
		rule.Actions = append(rule.Actions, a)
	}
	return rule, nil
}

func invalidForm(msg string, args ...any) error { return i18n.Wrap(pages.ErrInvalid, msg, args...) }

func (h autoHandlers) failForm(w http.ResponseWriter, r *http.Request, rule automations.Rule, editing bool, err error) {
	if !errors.Is(err, pages.ErrInvalid) {
		h.fail(w, r, err)
		return
	}
	v, verr := h.view(r)
	if verr != nil {
		h.fail(w, r, verr)
		return
	}
	v.Rule, v.Editing = rule, editing
	msg := i18n.LocalizePage(err, v.Lang)
	msg = strings.TrimPrefix(strings.TrimPrefix(msg, pages.ErrInvalid.Error()), ": ")
	v.Error = strings.TrimSpace(msg)
	h.render(w, http.StatusBadRequest, v)
}

func (h autoHandlers) create(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	rule, err := h.parse(r)
	if err == nil {
		rule, err = h.d.Automations.Create(r.Context(), u, rule)
	}
	if err != nil {
		h.failForm(w, r, rule, false, err)
		return
	}
	http.Redirect(w, r, "/automations/"+strconv.FormatInt(rule.ID, 10), http.StatusSeeOther)
}

func (h autoHandlers) update(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := ruleParam(r)
	var rule automations.Rule
	if err == nil {
		rule, err = h.parse(r)
	}
	if err == nil {
		rule.ID = id
		rule, err = h.d.Automations.Update(r.Context(), u, id, rule)
	}
	if err != nil {
		h.failForm(w, r, rule, true, err)
		return
	}
	http.Redirect(w, r, "/automations/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (h autoHandlers) toggle(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := ruleParam(r)
	if err == nil {
		err = h.d.Automations.SetEnabled(r.Context(), u, id, r.PostFormValue("on") == "1")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/automations/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (h autoHandlers) remove(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := ruleParam(r)
	if err == nil {
		err = h.d.Automations.Delete(r.Context(), u.ID, id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/automations", http.StatusSeeOther)
}
