package web

import (
	"encoding/json"
	"net/http"
	"slices"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/live/doc"
)

const (
	decisionsPath  = "/decisions"
	maxSearchRunes = 80
	foundDecisions = doc.MaxLinks
)

type decisionHandlers struct{ pageHandlers }

func (h decisionHandlers) routes(mux *http.ServeMux, read func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+decisionsPath, read(h.list))
	mux.Handle("GET "+decisionsPath+"/find", read(h.find))
}

type decisionView struct {
	Items              []decisionItem
	More               bool
	Building, Filtered bool
	Cut                bool
	Max                int
	Query, Status      string
	Page               string
	Who                int64
	Statuses           []string
	Pages              []doc.DecisionPage
	People             []doc.DecisionPerson
}

type decisionItem struct {
	doc.Decision
	On string
}

func cutQuery(s string) string {
	if r := []rune(s); len(r) > maxSearchRunes {
		return string(r[:maxSearchRunes])
	}
	return s
}

func (h decisionHandlers) list(w http.ResponseWriter, r *http.Request) {
	v, in, ctx := h.data(r, "decisions.title"), r.URL.Query(), r.Context()
	d := &decisionView{Query: cutQuery(in.Get("q")), Status: in.Get("status"), Page: in.Get("page"), Statuses: doc.Statuses, Max: doc.MaxDecisions}
	if !slices.Contains(doc.Statuses, d.Status) {
		d.Status = ""
	}
	d.Who, _ = strconv.ParseInt(in.Get("who"), 10, 64)
	d.Filtered = d.Query != "" || d.Status != "" || d.Page != "" || d.Who != 0
	building, err := h.d.Decisions.CatchUp(ctx, v.User.ID)
	d.Building = building
	var list []doc.Decision
	if err == nil {
		list, d.More, err = h.d.Decisions.List(ctx, doc.DecisionQuery{Viewer: v.User.ID, Words: d.Query, Status: d.Status, Page: d.Page, Who: d.Who})
	}
	if err == nil {
		d.Pages, d.People, d.Cut, err = h.d.Decisions.Choices(ctx, v.User.ID)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	day := dateText(v.Lang, dayLayouts)
	for _, x := range list {
		d.Items = append(d.Items, decisionItem{x, day(x.Day)})
	}
	v.Decisions = d
	w.Header().Set("Cache-Control", "no-store")
	render(w, "decisions", "layout", http.StatusOK, v)
}

func (h decisionHandlers) find(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	in := r.URL.Query()
	out, err := h.d.Decisions.Listed(r.Context(), doc.DecisionQuery{Viewer: u.ID, Words: cutQuery(in.Get("q")), Links: in["link"], Except: in.Get("except"), Limit: foundDecisions}, h.d.Cfg.AppOrigin)
	var body []byte
	if err == nil {
		body, err = json.Marshal(out)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}
