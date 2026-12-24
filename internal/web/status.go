package web

import (
	"context"
	"errors"
	"net/http"
	"time"

	"teampages/internal/archive"
	"teampages/internal/auth"
	"teampages/internal/monitor"
	"teampages/internal/pages"
	"teampages/internal/pageviews"
)

type errorRecorder struct {
	http.ResponseWriter
	r     *http.Request
	m     *monitor.Monitor
	wrote bool
}

func recordErrors(w http.ResponseWriter, r *http.Request, m *monitor.Monitor) http.ResponseWriter {
	return &errorRecorder{ResponseWriter: w, r: r, m: m}
}

func (e *errorRecorder) WriteHeader(code int) {
	if !e.wrote && code >= 200 {
		e.wrote = true
		if code >= 500 && !errors.Is(e.r.Context().Err(), context.Canceled) {
			e.m.ServerError(routeOf(e.r), code)
		}
	}
	e.ResponseWriter.WriteHeader(code)
}

func (e *errorRecorder) Write(b []byte) (int, error) {
	e.wrote = true
	return e.ResponseWriter.Write(b)
}

func (e *errorRecorder) Unwrap() http.ResponseWriter { return e.ResponseWriter }

func routeOf(r *http.Request) string {
	if r.Pattern != "" {
		return r.Pattern
	}
	return r.Method + " (trang nội dung)"
}

type counterRow struct {
	Name string
	monitor.Counter
}

type statusView struct {
	monitor.Report
	Uptime   string
	Counters []counterRow
	Top      []pageviews.TopPage
	Check    *archive.CheckStatus
	Files    pages.FileCounts
}

func (h pageHandlers) status(w http.ResponseWriter, r *http.Request) {
	rep, err := h.d.Monitor.Report(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.data(r, "common.status")
	v.Health = &statusView{Report: rep, Uptime: rep.Uptime.Round(time.Minute).String(), Counters: []counterRow{
		{"Ảnh thu nhỏ", rep.Counters[monitor.KindThumbs]},
		{"Xuất file", rep.Counters[monitor.KindExport]},
		{"Thông báo đẩy", rep.Counters[monitor.KindPush]},
		{"Kênh thông báo", rep.Counters[monitor.KindChannels]},
		{"Lượt xem", rep.Counters[monitor.KindViews]},
		{"Email tóm tắt", rep.Counters[monitor.KindDigest]},
	}}
	if v.Health.Files, err = h.d.Pages.FileCounts(r.Context()); err != nil {
		h.fail(w, r, err)
		return
	}
	if h.d.checksBackups() {
		s := h.d.Backups.Status(time.Now())
		v.Health.Check = &s
	}
	if h.d.Views != nil {
		if v.Health.Top, err = h.d.Views.Top(r.Context(), topPagesShown); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	render(w, "status", "layout", http.StatusOK, v)
}

func (d Deps) checksBackups() bool { return d.Backups != nil && d.Backups.Dir != "" }

func (h pageHandlers) checkBackup(w http.ResponseWriter, r *http.Request) {
	if !h.d.checksBackups() {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	if !h.d.Backups.Status(time.Now()).Running {
		h.d.Backups.Request()
	}
	http.Redirect(w, r, "/admin/status#backup-title", http.StatusSeeOther)
}

func (h pageHandlers) backupAlertFunc(u auth.User) func() []string {
	if !u.IsAdmin || !h.d.checksBackups() {
		return nil
	}
	return func() []string { return h.d.Backups.Status(time.Now()).Causes() }
}
