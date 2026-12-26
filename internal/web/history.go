package web

import (
	"errors"
	"html/template"
	"net/http"
	"strconv"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/content"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
)

var historyTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["versions"].Clone()).ParseFS(templateFS, "templates/_history_dialog.html"))
})

var snapshotReasons = map[string]string{
	"auto":       "Tự động",
	"batch":      "Trước lượt ghi lớn",
	"checkpoint": "Trước khi nhập",
	"restore":    "Trước khi khôi phục",
	"draft":      "Trước khi xuất bản bản nháp",
}

type historyView struct {
	Lang      string
	Page      pages.Page
	Snapshots []live.Snapshot
	CanEdit   bool
	CSRF      string
	Reasons   map[string]string
	URL       string
	KeptPolls []string
}

func (h pageHandlers) historyFail(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, pages.ErrLocked):
		h.fail(w, r, err)
	case errors.Is(err, live.ErrNotLive):
		h.fail(w, r, pages.ErrNotFound)
	case errors.Is(err, live.ErrRate):
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusTooManyRequests)
	case errors.As(err, new(*live.RefusedError)):
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusConflict)
	case errors.Is(err, live.ErrLimit):
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusRequestEntityTooLarge)
	default:
		h.fail(w, r, err)
	}
}

func renderHistory(w http.ResponseWriter, block string, v historyView) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := historyTmpl.For(v.Lang).ExecuteTemplate(w, block, v); err != nil {
		http.Error(w, "render failed", http.StatusInternalServerError)
	}
}

func (h pageHandlers) historyDialog(w http.ResponseWriter, r *http.Request) { h.historyWith(w, r, nil) }

func (h pageHandlers) historyWith(w http.ResponseWriter, r *http.Request, keptPolls []string) {
	d := h.data(r, "")
	p, err := h.d.Pages.Get(r.Context(), d.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	snaps, err := h.d.Live.History(r.Context(), d.User.ID, p.ID)
	if err != nil {
		h.historyFail(w, r, err)
		return
	}
	renderHistory(w, "history-dialog", historyView{Lang: d.Lang, Page: p, Snapshots: snaps, CSRF: d.CSRF, Reasons: snapshotReasons, KeptPolls: keptPolls,
		CanEdit: p.MyRole >= pages.RoleEdit && p.DeletedAt == nil && p.LockedAt == nil})
}

func (h pageHandlers) historyPreview(w http.ResponseWriter, r *http.Request) {
	d := h.data(r, "")
	sid, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil || sid <= 0 {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	p, err := h.d.Pages.Get(r.Context(), d.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if p.LiveKind == "" {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	if !h.d.Live.AllowPreview(d.User.ID) {
		http.Error(w, live.ErrRate.Error(), http.StatusTooManyRequests)
		return
	}
	tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: p.ID, Version: p.CurrentVersion,
		Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL), UserID: d.User.ID, Session: d.User.Session, Snapshot: sid})
	renderHistory(w, "history-preview", historyView{Lang: d.Lang, URL: content.URL(h.d.Cfg.ContentOrigin, tok, "index.html")})
}

func (h pageHandlers) restoreSnapshot(w http.ResponseWriter, r *http.Request) {
	d := h.data(r, "")
	sid, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil || sid <= 0 {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	id := r.PathValue("id")
	if err := dashboard.ConfirmChange(r.Context(), h.d.Live, h.d.Pages, d.User, id, r.PostFormValue("confirm"), dashboard.RestoredFrom(r.Context(), h.d.Live, d.User, sid)); err != nil {
		h.historyFail(w, r, err)
		return
	}
	done, err := h.d.Live.Restore(r.Context(), d.User.ID, id, sid)
	if err != nil {
		h.historyFail(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") == "true" {
		h.historyWith(w, r, done.Kept)
		return
	}
	http.Redirect(w, r, "/a/"+id, http.StatusSeeOther)
}
