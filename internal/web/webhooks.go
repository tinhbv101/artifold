package web

import (
	"context"
	"errors"
	"html/template"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/calfeed"
	"teampages/internal/events"
	"teampages/internal/pages"
	"teampages/internal/webhooks"
)

var hooksTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/webhooks.html"))
})

var eventLabels = map[string]string{
	events.PageCreated: "Trang mới", events.PageVersioned: "Phiên bản mới", events.FormResponse: "Câu trả lời biểu mẫu", events.FormApproval: "Kết quả duyệt biểu mẫu",
	events.ReviewDecided: "Kết quả duyệt", events.TaskMoved: "Thẻ việc đổi cột",
}

type eventOpt struct{ ID, Label string }

// hooksView feeds the "Webhook và lịch" settings page.
type hooksView struct {
	viewData
	Incoming   []webhooks.Incoming
	Outgoing   []webhooks.Outgoing
	Targets    []pages.Page
	Workspaces []pages.Workspace
	Events     []eventOpt
	Feed       calfeed.Feed
	NewURL     string
	NewSecret  string
	CalURL     string
	Error      string
	Log        []webhooks.Delivery
	LogTitle   string
}

type hookHandlers struct {
	pageHandlers
}

func (h hookHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /settings/webhooks", read(h.settings))
	mux.Handle("POST /settings/webhooks/in", write(h.createIncoming))
	mux.Handle("POST /settings/webhooks/in/{hid}/rotate", write(h.rotateIncoming))
	mux.Handle("POST /settings/webhooks/in/{hid}/resume", write(h.hookAction(h.d.Webhooks.ResumeIncoming)))
	mux.Handle("POST /settings/webhooks/in/{hid}/delete", write(h.hookAction(h.d.Webhooks.DeleteIncoming)))
	mux.Handle("POST /settings/webhooks/out", write(h.createOutgoing))
	mux.Handle("POST /settings/webhooks/out/{hid}/delete", write(h.hookAction(h.d.Webhooks.DeleteOutgoing)))
	mux.Handle("GET /settings/webhooks/{kind}/{hid}/log", read(h.deliveries))
	mux.HandleFunc("POST /hooks/in/{token}", h.d.Webhooks.ServeIncoming)
	if h.d.Calendar != nil {
		mux.Handle("POST /settings/calendar/rotate", write(h.rotateCalendar))
		mux.Handle("POST /settings/calendar/pinned", write(h.calendarPinned))
		mux.Handle("POST /settings/calendar/delete", write(h.calendarDelete))
		mux.HandleFunc("GET /cal/{file}", h.d.Calendar.ServeICS)
	}
}

func (h hookHandlers) view(r *http.Request) (hooksView, error) {
	v := hooksView{viewData: h.data(r, "common.webhooks_calendar")}
	v.AssetVersion = assetVersion
	ctx, u := r.Context(), v.User
	var err error
	if v.Incoming, err = h.d.Webhooks.ListIncoming(ctx, u.ID); err != nil {
		return v, err
	}
	if v.Outgoing, err = h.d.Webhooks.ListOutgoing(ctx, u.ID); err != nil {
		return v, err
	}
	for _, kind := range []string{"sheet", "tasks"} {
		list, err := h.d.Pages.List(ctx, u, pages.ListFilter{Tab: pages.TabAll, Kind: kind})
		if err != nil {
			return v, err
		}
		v.Targets = append(v.Targets, slices.DeleteFunc(list, func(p pages.Page) bool { return p.MyRole < pages.RoleEdit })...)
	}
	if v.Workspaces, err = h.d.Pages.Workspaces(ctx, u); err != nil {
		return v, err
	}
	for _, ev := range events.Types {
		v.Events = append(v.Events, eventOpt{ev, i18n.Phrase(v.Lang, eventLabels[ev])})
	}
	if h.d.Calendar != nil {
		v.Feed, err = h.d.Calendar.Feed(ctx, u.ID)
	}
	return v, err
}

func renderHooks(w http.ResponseWriter, status int, v hooksView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := hooksTmpl.For(v.Lang).ExecuteTemplate(w, "layout", v); err != nil {
		log.Printf("render webhooks: %v", err)
	}
}

func (h hookHandlers) show(w http.ResponseWriter, r *http.Request, fill func(*hooksView)) {
	v, err := h.view(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	fill(&v)
	renderHooks(w, http.StatusOK, v)
}

// failForm shows a validation error on the page itself; other errors take the usual error path.
func (h hookHandlers) failForm(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, pages.ErrInvalid) {
		h.fail(w, r, err)
		return
	}
	v, verr := h.view(r)
	if verr != nil {
		h.fail(w, r, verr)
		return
	}
	v.Error = strings.TrimPrefix(i18n.LocalizePage(err, v.Lang), pages.ErrInvalid.Error()+": ")
	renderHooks(w, http.StatusBadRequest, v)
}

func (h hookHandlers) settings(w http.ResponseWriter, r *http.Request) {
	h.show(w, r, func(*hooksView) {})
}

func pageRef(s string) string {
	s = strings.TrimSpace(s)
	if _, after, ok := strings.Cut(s, "/a/"); ok {
		s = after
	}
	s, _, _ = strings.Cut(s, "/")
	s, _, _ = strings.Cut(s, "?")
	return s
}

func sheetColumns(text string) []webhooks.ColumnMap {
	var out []webhooks.ColumnMap
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		i := strings.IndexAny(line, "=:")
		if i < 0 {
			out = append(out, webhooks.ColumnMap{Col: line})
			continue
		}
		out = append(out, webhooks.ColumnMap{Col: line[:i], Path: line[i+1:]})
	}
	return out
}

func (h hookHandlers) createIncoming(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id := pageRef(r.PostFormValue("page_id"))
	p, err := h.d.Pages.Access(r.Context(), u.ID, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	m := webhooks.Mapping{Column: r.PostFormValue("column"), Title: r.PostFormValue("title"), Desc: r.PostFormValue("desc"),
		Assignee: r.PostFormValue("assignee"), Due: r.PostFormValue("due"), Labels: r.PostFormValue("labels")}
	if p.LiveKind == "sheet" {
		m = webhooks.Mapping{Tab: r.PostFormValue("tab"), Columns: sheetColumns(r.PostFormValue("columns"))}
	}
	_, tok, err := h.d.Webhooks.CreateIncoming(r.Context(), u, id, r.PostFormValue("name"), m)
	if err != nil {
		h.failForm(w, r, err)
		return
	}
	h.show(w, r, func(v *hooksView) { v.NewURL = h.d.Webhooks.IncomingURL(tok) })
}

func hookParam(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("hid"), 10, 64)
	if err != nil {
		return 0, pages.ErrNotFound
	}
	return id, nil
}

func (h hookHandlers) rotateIncoming(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := hookParam(r)
	var tok string
	if err == nil {
		tok, err = h.d.Webhooks.RotateIncoming(r.Context(), u.ID, id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.show(w, r, func(v *hooksView) { v.NewURL = h.d.Webhooks.IncomingURL(tok) })
}

func (h hookHandlers) hookAction(do func(ctx context.Context, uid, id int64) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		id, err := hookParam(r)
		if err == nil {
			err = do(r.Context(), u.ID, id)
		}
		if err != nil {
			h.failForm(w, r, err)
			return
		}
		http.Redirect(w, r, "/settings/webhooks", http.StatusSeeOther)
	}
}

func (h hookHandlers) createOutgoing(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := r.ParseForm(); err != nil {
		h.fail(w, r, err)
		return
	}
	var ws int64
	page := pageRef(r.PostFormValue("page_id"))
	if v := r.PostFormValue("workspace_id"); v != "" && page == "" {
		ws, _ = strconv.ParseInt(v, 10, 64)
	}
	_, secret, err := h.d.Webhooks.CreateOutgoing(r.Context(), u, page, ws, r.PostFormValue("url"), r.PostForm["events"])
	if err != nil {
		h.failForm(w, r, err)
		return
	}
	h.show(w, r, func(v *hooksView) { v.NewSecret = secret })
}

func (h hookHandlers) deliveries(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	kind := r.PathValue("kind")
	id, err := hookParam(r)
	var list []webhooks.Delivery
	if err == nil {
		list, err = h.d.Webhooks.Deliveries(r.Context(), u.ID, kind, id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	title := "Nhật ký webhook nhận"
	if kind == "out" {
		title = "Nhật ký webhook gửi"
	}
	h.show(w, r, func(v *hooksView) { v.Log, v.LogTitle = list, i18n.Phrase(v.Lang, title) })
}

func (h hookHandlers) rotateCalendar(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	tok, err := h.d.Calendar.Rotate(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	h.show(w, r, func(v *hooksView) { v.CalURL = h.d.Calendar.URL(tok) })
}

func (h hookHandlers) calendarPinned(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Calendar.SetPinned(r.Context(), u.ID, r.PostFormValue("on") == "1"); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings/webhooks#calendar", http.StatusSeeOther)
}

func (h hookHandlers) calendarDelete(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Calendar.Revoke(r.Context(), u.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/settings/webhooks#calendar", http.StatusSeeOther)
}
