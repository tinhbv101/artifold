package web

import (
	"bytes"
	"net/http"
	"strconv"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

var readStates = map[string]string{"read": "reads.state_read", "waiting": "reads.state_waiting", "lost": "reads.state_lost"}

type readHandlers struct{ pageHandlers }

func (h readHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /a/{id}/reads", read(h.panel))
	mux.Handle("GET /a/{id}/reads/new", read(h.dialog))
	mux.Handle("GET /a/{id}/reads/{round}/export.csv", read(h.export))
	mux.Handle("POST /a/{id}/reads", write(h.action(h.ask)))
	mux.Handle("POST /a/{id}/reads/{round}/confirm", write(h.action(h.confirm)))
	mux.Handle("POST /a/{id}/reads/{round}/remind", write(h.action(h.remind)))
}

func (h pageHandlers) loadReads(r *http.Request, v *viewData) error {
	if v.Page.DeletedAt != nil {
		return nil
	}
	st, err := h.d.Pages.ReadState(r.Context(), v.User, v.Page.ID)
	v.Reads = &st
	return err
}

// ReadPending reports whether the page waits for the viewer's own confirmation.
func (v viewData) ReadPending() bool {
	return v.Reads != nil && v.Reads.Mine != nil && v.Reads.Mine.ConfirmedAt.IsZero()
}

func (h readHandlers) dialog(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	var err error
	if v.Page, err = h.d.Pages.Get(r.Context(), v.User, r.PathValue("id")); err == nil {
		v.Readers, err = h.d.Pages.ReadCandidates(r.Context(), v.User, v.Page.ID)
	}
	if err == nil {
		v.Groups, err = h.d.Pages.Groups(r.Context())
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Today = time.Now().Format(dateLayout)
	render(w, "reads", "read-dialog", http.StatusOK, v)
}

func (h readHandlers) panel(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	n := 0
	if q := r.URL.Query().Get("round"); q != "" {
		var err error
		if n, err = strconv.Atoi(q); err != nil {
			h.fail(w, r, pages.ErrNotFound)
			return
		}
	}
	rep, err := h.d.Pages.ReadRound(r.Context(), v.User, r.PathValue("id"), n)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.ReadReport = &rep
	w.Header().Set("Cache-Control", "no-store")
	render(w, "reads", "read-panel", http.StatusOK, v)
}

func postedInts(r *http.Request, field string) ([]int64, error) {
	var out []int64
	for _, s := range r.PostForm[field] {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, pages.ErrInvalid
		}
		out = append(out, n)
	}
	return out, nil
}

func (h readHandlers) ask(r *http.Request, u auth.User, id string) (string, error) {
	if err := r.ParseForm(); err != nil {
		return "", err
	}
	q := pages.ReadAsk{Everyone: r.PostFormValue("who") == "all", Due: r.PostFormValue("due")}
	if !q.Everyone {
		groups, err := postedInts(r, "groups")
		if err != nil {
			return "", err
		}
		q.Emails, q.Groups = r.PostForm["people"], groups
	}
	_, err := h.d.Pages.AskRead(r.Context(), u, id, q)
	return "/a/" + id + "#reads-panel", err
}

func roundOf(r *http.Request) (int, error) {
	n, err := strconv.Atoi(r.PathValue("round"))
	if err != nil || n < 1 {
		return 0, pages.ErrNotFound
	}
	return n, nil
}

func (h readHandlers) confirm(r *http.Request, u auth.User, id string) (string, error) {
	n, err := roundOf(r)
	if err != nil {
		return "", err
	}
	return "/a/" + id, h.d.Pages.ConfirmRead(r.Context(), u, id, n)
}

func (h readHandlers) remind(r *http.Request, u auth.User, id string) (string, error) {
	n, err := roundOf(r)
	if err != nil {
		return "", err
	}
	return "/a/" + id + "#reads-panel", h.d.Pages.RemindRead(r.Context(), u, id, n)
}

func (h readHandlers) export(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	n, err := roundOf(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	rep, err := h.d.Pages.ReadRound(r.Context(), u, r.PathValue("id"), n)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	lang := reqLang(r)
	rows := make([][]livedb.Cell, 0, len(rep.People))
	for _, p := range rep.People {
		at := ""
		if !p.ConfirmedAt.IsZero() {
			at = p.ConfirmedAt.Local().Format("2006-01-02 15:04")
		}
		rows = append(rows, []livedb.Cell{{Text: p.Name}, {Text: p.Email}, {Text: i18n.T(lang, readStates[p.State()])}, {Text: at}})
	}
	var buf bytes.Buffer
	buf.WriteString("\ufeff")
	head := []string{i18n.T(lang, "reads.col_name"), i18n.T(lang, "common.email"), i18n.T(lang, "reads.col_state"), i18n.T(lang, "reads.col_at")}
	if err := livedb.WriteCSV(&buf, head, rows); err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", sheet.ContentDisposition(rep.PageTitle, "csv"))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}
