package web

import (
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/workload"
)

const workloadPath = "/workload"

type workloadHandlers struct{ pageHandlers }

func (h workloadHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET "+workloadPath, read(h.show))
	mux.Handle("POST "+workloadPath+"/hours", write(h.setHours))
}

type workloadView struct {
	workload.View
	Query             workload.Query
	Members           []workload.Person
	Prev, Next, Reset string
}

func (h workloadHandlers) show(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "workload.title")
	in := r.URL.Query()
	q := workload.Query{From: in.Get("from"), Board: in.Get("board"), Person: in.Get("person"), Week: in.Get("week")}
	who, err := strconv.ParseInt(in.Get("who"), 10, 64)
	if q.Who = who; err != nil {
		q.Week = ""
	}
	res, err := h.d.Workload.View(r.Context(), v.User, q)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	wv := &workloadView{View: res, Query: q}
	wv.Query.From = res.Weeks[0]
	wv.Prev, wv.Next, wv.Reset = wv.link(shiftWeeks(res.Weeks[0], -workload.Weeks)), wv.link(shiftWeeks(res.Weeks[0], workload.Weeks)), wv.link("")
	if v.User.IsAdmin {
		if wv.Members, err = h.d.Workload.Members(r.Context(), v.User); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	v.Workload = wv
	w.Header().Set("Cache-Control", "no-store")
	render(w, "workload", "layout", http.StatusOK, v)
}

func shiftWeeks(monday string, n int) string {
	t, err := time.Parse(dateLayout, monday)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, 7*n).Format(dateLayout)
}

func (v *workloadView) values(from string) url.Values {
	out := url.Values{}
	for k, s := range map[string]string{"from": from, "board": v.Query.Board, "person": v.Query.Person} {
		if s != "" {
			out.Set(k, s)
		}
	}
	return out
}

func (v *workloadView) link(from string) string {
	return strings.TrimSuffix(workloadPath+"?"+v.values(from).Encode(), "?")
}

// CellURL opens the list of cards behind one cell of the table.
func (v *workloadView) CellURL(person int64, week string) string {
	out := v.values(v.Query.From)
	out.Set("who", strconv.FormatInt(person, 10))
	out.Set("week", week)
	return workloadPath + "?" + out.Encode() + "#cards"
}

func (v *workloadView) IsPicked(person int64, week string) bool {
	return v.Picked != nil && v.Picked.ID == person && v.Query.Week == week
}

func (h workloadHandlers) setHours(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	person := u.ID
	if p := r.PostFormValue("person"); p != "" {
		person, _ = strconv.ParseInt(p, 10, 64)
	}
	var hours *float64
	if s := strings.TrimSpace(r.PostFormValue("hours")); s != "" {
		n, err := strconv.ParseFloat(s, 64)
		if err != nil {
			n = math.NaN()
		}
		hours = &n
	}
	if err := h.d.Workload.SetHours(r.Context(), u, person, hours); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, workloadPath, http.StatusSeeOther)
}

func hoursText(lang string) func(workload.Hours) string {
	return func(h workload.Hours) string {
		if lang == i18n.VI {
			return strings.Replace(h.String(), ".", ",", 1)
		}
		return h.String()
	}
}

func personText(lang string) func(workload.Person) string {
	return func(p workload.Person) string {
		if p.State == workload.StateMember {
			return p.Name
		}
		label := i18n.T(lang, "workload.state_"+p.State)
		if p.Name == "" {
			return label
		}
		return p.Name + " (" + label + ")"
	}
}

func dateText(lang string, layouts map[string]string) func(string) string {
	return func(date string) string {
		t, err := time.Parse(dateLayout, date)
		if err != nil {
			return ""
		}
		return t.Format(layouts[lang])
	}
}
