package web

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/agenda"
	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/paths"
	"teampages/internal/teamevents"
)

const (
	workPath      = "/my-work"
	remindersPath = workPath + "?kind=" + agenda.KindReminder
	zoneCookie    = "tz"
	workStep      = 200
)

var (
	guestKinds  = []string{agenda.KindCard, agenda.KindRow, agenda.KindTask, agenda.KindReminder}
	agendaIcons = map[string]string{agenda.KindCard: "tasks", agenda.KindTask: "doc", agenda.KindRow: "db", agenda.KindReview: "comment", agenda.KindApproval: "check",
		agenda.KindRead: "log", agenda.KindReviewDay: "history", agenda.KindReminder: "bell", agenda.KindEvent: "calendar", agenda.KindAway: "sun", agenda.KindPath: "branch"}
)

type workHandlers struct{ pageHandlers }

func (h workHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+workPath, read(h.show))
	mux.Handle("POST "+workPath+"/done", write(h.done))
	mux.Handle("POST "+workPath+"/undo", write(h.undo))
}

type agendaRow struct {
	agenda.Entry
	CSRF, Filter string
	Fixed, Focus bool
	When, Clock  string
	First        bool
	Show         int
}

func (r agendaRow) Icon() string { return agendaIcons[r.Kind] }

type workGroup struct {
	Name  string
	Total int
	Rows  []agendaRow
}

type workView struct {
	agenda.List
	Kind      string
	Kinds     []string
	Groups    []workGroup
	KnownZone bool
	ZoneSent  string
	Note      string
	Undo      agenda.Undo
	Show      int
}

func (h pageHandlers) zoneOf(r *http.Request) (loc *time.Location, sent string, known bool) {
	if c, err := r.Cookie(zoneCookie); err == nil {
		sent, _ = url.PathUnescape(c.Value)
	}
	if loc, known = agenda.Zone(sent); !known {
		loc = h.d.Agenda.ServerZone()
	}
	return loc, sent, known
}

func kindsFor(u auth.User, kinds []string) []string {
	if !u.External {
		return kinds
	}
	return slices.DeleteFunc(slices.Clone(kinds), func(k string) bool { return !slices.Contains(guestKinds, k) })
}

func shown(s string) int {
	n, _ := strconv.Atoi(s)
	return min(max(n, workStep), agenda.MaxEntries+teamevents.MaxListed+paths.MaxListed)
}

func (h workHandlers) show(w http.ResponseWriter, r *http.Request) {
	h.list(w, r, r.URL.Query().Get("kind"), workView{Show: shown(r.URL.Query().Get("show"))}, "")
}

func (h workHandlers) list(w http.ResponseWriter, r *http.Request, kind string, wv workView, focus string) {
	v := h.data(r, "work.title")
	zone, sent, known := h.zoneOf(r)
	list, err := h.d.Agenda.Mine(r.Context(), v.User, kind, zone)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	wv.List, wv.Kind, wv.Kinds, wv.ZoneSent, wv.KnownZone = list, kind, kindsFor(v.User, agenda.MineKinds), sent, known
	byGroup, left := map[string][]agendaRow{}, wv.Show
	for _, e := range list.Entries {
		g := e.Group(list.Today)
		row := agendaRow{Entry: e, CSRF: v.CSRF, Filter: kind, Show: wv.Show, Focus: focus != "" && focus == e.Page+"/"+e.ID}
		if e.Event != nil {
			row.When = eventWhen(v.Lang, *e.Event, zone)
		}
		byGroup[g] = append(byGroup[g], row)
	}
	for _, g := range agenda.Groups {
		if rows := byGroup[g]; len(rows) > 0 {
			group := workGroup{g, len(rows), rows[:min(left, len(rows))]}
			if i := left - workStep; wv.Show > workStep && i >= 0 && i < len(group.Rows) {
				group.Rows[i].First = true
			}
			left -= len(group.Rows)
			wv.Groups = append(wv.Groups, group)
		}
	}
	v.Work = &wv
	w.Header().Set("Cache-Control", "no-store")
	render(w, "my-work", h.block(r), http.StatusOK, v)
}

func (h workHandlers) block(r *http.Request) string {
	if r.Header.Get("HX-Request") == "true" {
		return "work"
	}
	return "layout"
}

func (h workHandlers) done(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	undo, err := h.d.Agenda.Tick(r.Context(), u, r.PostFormValue("kind"), r.PostFormValue("page"), r.PostFormValue("id"))
	if err != nil {
		h.historyFail(w, r, err)
		return
	}
	wv := workView{Show: shown(r.PostFormValue("show")), Undo: undo, Note: i18n.T(reqLang(r), "work.already_done")}
	if undo.ID != "" {
		wv.Note = i18n.T(reqLang(r), "work.done_0", cmp.Or(undo.Title, i18n.T(reqLang(r), "work.untitled")))
	}
	h.list(w, r, r.PostFormValue("filter"), wv, "")
}

func (h workHandlers) undo(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	was := agenda.Undo{Kind: r.PostFormValue("kind"), Page: r.PostFormValue("page"), ID: r.PostFormValue("id"), Column: r.PostFormValue("column"), At: r.PostFormValue("at"),
		DoneColumn: r.PostFormValue("done_column"), DoneAt: r.PostFormValue("done_at")}
	changed, err := h.d.Agenda.Untick(r.Context(), u, was)
	if err != nil {
		h.historyFail(w, r, err)
		return
	}
	note := "work.undone"
	if !changed {
		note = "work.not_done_any_more"
	}
	h.list(w, r, r.PostFormValue("filter"), workView{Show: shown(r.PostFormValue("show")), Note: i18n.T(reqLang(r), note)}, was.Page+"/"+was.ID)
}

// KindURL narrows My work to one kind; an empty kind is everything.
func (v *workView) KindURL(kind string) string {
	return strings.TrimSuffix(workPath+"?kind="+kind, "?kind=")
}

// MoreURL shows the next entries too and goes to the first of them; it is empty when all are shown.
func (v *workView) MoreURL() string {
	if v.Show >= len(v.Entries) {
		return ""
	}
	q := url.Values{"show": {strconv.Itoa(v.Show + workStep)}}
	if v.Kind != "" {
		q.Set("kind", v.Kind)
	}
	return workPath + "?" + q.Encode() + "#more"
}
