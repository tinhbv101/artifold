package web

import (
	"net/http"
	"time"

	"teampages/internal/monitor"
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
		if code >= 500 {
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
}

func (h pageHandlers) status(w http.ResponseWriter, r *http.Request) {
	rep, err := h.d.Monitor.Report(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.data(r, "Tình trạng")
	v.Health = &statusView{Report: rep, Uptime: rep.Uptime.Round(time.Minute).String(), Counters: []counterRow{
		{"Ảnh thu nhỏ", rep.Counters[monitor.KindThumbs]},
		{"Xuất file", rep.Counters[monitor.KindExport]},
		{"Thông báo đẩy", rep.Counters[monitor.KindPush]},
		{"Kênh thông báo", rep.Counters[monitor.KindChannels]},
	}}
	render(w, "status", "layout", http.StatusOK, v)
}
