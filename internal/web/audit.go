package web

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/archive"
	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/pages"
)

type auditView struct {
	Entries                        []audit.Entry
	Actions                        []struct{ Action, Label string }
	User, Action, PageID, From, To string
	Owner                          bool
	PageTitle                      string
}

func parseDay(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		return time.Time{}, i18n.Wrap(pages.ErrInvalid, "ngày không hợp lệ: {0}", strconv.Quote(s))
	}
	return t, nil
}

func (h pageHandlers) adminAudit(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	av := &auditView{Actions: audit.Labels, User: q.Get("user"), Action: q.Get("action"), PageID: q.Get("page"),
		From: q.Get("from"), To: q.Get("to")}
	f := audit.Filter{ActorEmail: av.User, Action: av.Action, PageID: av.PageID}
	from, err := parseDay(av.From)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	to, err := parseDay(av.To)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f.From = from
	if !to.IsZero() {
		f.To = to.AddDate(0, 0, 1)
	}
	if av.Entries, err = h.d.Audit.List(r.Context(), f); err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.data(r, "common.audit_log")
	v.Audit = av
	render(w, "audit", "layout", http.StatusOK, v)
}

func (h pageHandlers) pageAudit(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "common.page_activity")
	p, err := h.d.Pages.Get(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if p.MyRole != pages.RoleOwner {
		h.fail(w, r, pages.ErrForbidden)
		return
	}
	av := &auditView{PageID: p.ID, Owner: true, PageTitle: p.Title}
	if av.Entries, err = h.d.Audit.List(r.Context(), audit.Filter{PageID: p.ID}); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Audit = av
	render(w, "audit", "layout", http.StatusOK, v)
}

func (h pageHandlers) exportAll(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.ZipExport.Start(r.Context(), u.ID); err != nil {
		switch {
		case errors.Is(err, archive.ErrTooBig):
			http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusRequestEntityTooLarge)
		case errors.Is(err, archive.ErrRate):
			http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusTooManyRequests)
		default:
			h.fail(w, r, err)
		}
		return
	}
	if h.d.Audit != nil {
		h.d.Audit.Record(r.Context(), u.ID, audit.ActionExportAll, "", nil)
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="artifold-`+time.Now().Format("20060102")+`.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	if err := h.d.ZipExport.Write(r.Context(), w, u, func() error {
		alive, err := h.d.Auth.SessionAlive(r.Context(), u.Session)
		if err == nil && !alive {
			err = auth.ErrNoSession
		}
		return err
	}); err != nil {
		log.Printf("export all for user %d: %v", u.ID, err)
	}
}
