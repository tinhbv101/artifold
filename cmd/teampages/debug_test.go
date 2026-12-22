package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"teampages/internal/db"
)

func TestDebugStatsReportTheProcess(t *testing.T) {
	d, err := db.Open(filepath.Join(t.TempDir(), "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	w := httptest.NewRecorder()
	debugMux(d).ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/debug/stats", nil))
	var st debugStats
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil || st.Goroutines < 1 || st.HeapMB <= 0 || st.PeakRSSMB < 1 || st.CPUSeconds <= 0 {
		t.Fatalf("stats = %+v, err = %v", st, err)
	}
}

func TestDebugRoutesStayOffTheApp(t *testing.T) {
	a, _ := newTestApp(t)
	for _, path := range []string{"/debug/stats", "/debug/pprof/"} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, path, nil)
		r.Host = appHost
		a.handler.ServeHTTP(w, r)
		if w.Code == http.StatusOK {
			t.Errorf("%s answers %d on the app listener", path, w.Code)
		}
	}
}
