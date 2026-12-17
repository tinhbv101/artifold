package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/db"
)

type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func newClock() *fakeClock { return &fakeClock{t: time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)} }

type hook struct {
	srv  *httptest.Server
	msgs chan string
}

func newHook(t *testing.T, status int) hook {
	t.Helper()
	h := hook{msgs: make(chan string, 20)}
	h.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Text string }
		if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			t.Errorf("method %s, content type %q", r.Method, r.Header.Get("Content-Type"))
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		h.msgs <- body.Text
		w.WriteHeader(status)
	}))
	t.Cleanup(h.srv.Close)
	return h
}

func (h hook) next(t *testing.T) string {
	t.Helper()
	select {
	case m := <-h.msgs:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no alert sent")
		return ""
	}
}

func (h hook) none(t *testing.T) {
	t.Helper()
	select {
	case m := <-h.msgs:
		t.Fatalf("unexpected alert %q", m)
	case <-time.After(100 * time.Millisecond):
	}
}

func TestAlerterRateLimitsPerKind(t *testing.T) {
	clk, h := newClock(), newHook(t, http.StatusOK)
	a := NewAlerter(h.srv.URL, "app.example.test", clk.now)

	if !a.Alert("disk", "Ổ đĩa sắp đầy") {
		t.Fatal("first alert not sent")
	}
	if got := h.next(t); got != "[app.example.test] Ổ đĩa sắp đầy" {
		t.Fatalf("text = %q", got)
	}
	clk.add(59 * time.Minute)
	if a.Alert("disk", "again") {
		t.Fatal("second disk alert within an hour was sent")
	}
	if !a.Alert("render", "Chrome lỗi") {
		t.Fatal("other kind was rate limited")
	}
	h.next(t)
	clk.add(time.Minute)
	if !a.Alert("disk", "again") {
		t.Fatal("disk alert after an hour not sent")
	}
	h.next(t)
	h.none(t)
}

func TestAlerterOffWithoutURL(t *testing.T) {
	var a *Alerter
	if a.Alert("disk", "x") {
		t.Fatal("nil alerter sent")
	}
	if NewAlerter("", "app", newClock().now).Alert("disk", "x") {
		t.Fatal("alerter without URL sent")
	}
}

func TestAlerterSendFailureLogsWithoutURL(t *testing.T) {
	h := newHook(t, http.StatusInternalServerError)
	secret := h.srv.URL + "/services/T000/B000/secret-token"
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	a := NewAlerter(secret, "app", newClock().now)
	a.Alert("disk", "x")
	h.next(t)
	a.Wait()

	h.srv.Close()
	a.Alert("render", "y")
	a.Wait()

	out := buf.String()
	if !strings.Contains(out, "alert") || strings.Contains(out, "secret-token") || strings.Contains(out, h.srv.URL) {
		t.Fatalf("log = %q", out)
	}
}

func TestCountersAndFailureAlert(t *testing.T) {
	clk, h := newClock(), newHook(t, http.StatusOK)
	m := New(Options{Now: clk.now, Alert: NewAlerter(h.srv.URL, "app", clk.now), Chrome: ChromeOK})

	m.Record(KindThumbs, nil)
	m.Record(KindExport, nil)
	m.Record(KindPush, errors.New("dial tcp 10.0.0.1:443: token=abc /var/lib/x"))
	m.Record(KindThumbs, context.DeadlineExceeded)

	r := m.Snapshot()
	if c := r.Counters[KindThumbs]; c.OK != 1 || c.Failed != 1 || c.LastErr != "quá thời gian" || !c.LastErrAt.Equal(clk.now()) {
		t.Fatalf("thumbs = %+v", c)
	}
	if c := r.Counters[KindPush]; c.Failed != 1 || c.LastErr != "thất bại" {
		t.Fatalf("push = %+v", c)
	}
	if c := r.Counters[KindExport]; c.OK != 1 || c.Failed != 0 || c.LastErr != "" {
		t.Fatalf("export = %+v", c)
	}

	for range 3 {
		clk.add(time.Minute)
		m.Record(KindExport, errors.New("capture"))
	}
	h.none(t)
	if m.Snapshot().Chrome != ChromeOK {
		t.Fatal("chrome failing after 4 failures")
	}
	clk.add(time.Minute)
	m.Record(KindThumbs, errors.New("render"))
	if got := h.next(t); !strings.Contains(got, "5") {
		t.Fatalf("alert = %q", got)
	}
	if m.Snapshot().Chrome != ChromeFailing {
		t.Fatal("chrome not failing after 5 failures")
	}
	m.Record(KindThumbs, nil)
	if m.Snapshot().Chrome != ChromeOK {
		t.Fatal("a success did not clear failing")
	}
	m.Record(KindPush, errors.New("x"))
	h.none(t)
}

func TestFailuresOutsideWindowDoNotAlert(t *testing.T) {
	clk, h := newClock(), newHook(t, http.StatusOK)
	m := New(Options{Now: clk.now, Alert: NewAlerter(h.srv.URL, "app", clk.now)})
	for range 6 {
		m.Record(KindThumbs, errors.New("x"))
		clk.add(3 * time.Minute)
	}
	h.none(t)
}

func TestServerErrorsKeepLastN(t *testing.T) {
	clk := newClock()
	m := New(Options{Now: clk.now})
	for i := range maxServerErrors + 5 {
		clk.add(time.Second)
		m.ServerError("GET /a/{id}", 500+i%2)
	}
	errs := m.Snapshot().Errors
	if len(errs) != maxServerErrors {
		t.Fatalf("len = %d", len(errs))
	}
	if !errs[0].At.Equal(clk.now()) || errs[0].Where != "GET /a/{id}" {
		t.Fatalf("newest first: %+v", errs[0])
	}
}

func TestMarkRunningDetectsUncleanExit(t *testing.T) {
	dir := t.TempDir()
	unclean, done, err := MarkRunning(dir)
	if err != nil || unclean {
		t.Fatalf("first start: unclean = %v, err = %v", unclean, err)
	}
	if err := done(); err != nil {
		t.Fatal(err)
	}
	if unclean, _, err = MarkRunning(dir); err != nil || unclean {
		t.Fatalf("after clean exit: unclean = %v, err = %v", unclean, err)
	}
	if unclean, _, err = MarkRunning(dir); err != nil || !unclean {
		t.Fatalf("after crash: unclean = %v, err = %v", unclean, err)
	}
	fi, err := os.Stat(filepath.Join(dir, markerFile))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("marker: %v %v", fi, err)
	}
}

func healthMonitor(t *testing.T, clk *fakeClock, freePct float64, chrome string, a *Alerter) *Monitor {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return New(Options{DB: d, DataDir: t.TempDir(), Now: clk.now, Alert: a, Chrome: chrome, Version: "abc123",
		Statfs: func(string) (uint64, uint64, error) { return uint64(freePct * 10), 1000, nil }})
}

func getHealth(t *testing.T, m *Monitor) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	m.ServeHTTP(w, httptest.NewRequest("GET", "/healthz", nil))
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", w.Body, err)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control = %q", cc)
	}
	return w.Code, body
}

func TestHealthz(t *testing.T) {
	clk := newClock()
	tests := []struct {
		name   string
		free   float64
		chrome string
		fails  int
		closed bool
		code   int
		db     string
		chr    string
	}{
		{"healthy", 50, ChromeOK, 0, false, 200, "ok", "ok"},
		{"chrome off", 50, ChromeOff, 0, false, 200, "ok", "off"},
		{"chrome check failed", 50, ChromeFailing, 0, false, 503, "ok", "failing"},
		{"renders failing", 50, ChromeOK, 5, false, 503, "ok", "failing"},
		{"low disk", 9, ChromeOK, 0, false, 503, "ok", "ok"},
		{"db down", 50, ChromeOK, 0, true, 503, "error", "ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := healthMonitor(t, clk, tt.free, tt.chrome, nil)
			for range tt.fails {
				m.Record(KindThumbs, errors.New("x"))
			}
			if tt.closed {
				m.o.DB.Close()
			}
			code, body := getHealth(t, m)
			if code != tt.code || body["db"] != tt.db || body["chrome"] != tt.chr || body["version"] != "abc123" ||
				body["ok"] != (tt.code == 200) || body["disk_free_pct"] != tt.free {
				t.Fatalf("code %d body %v", code, body)
			}
			if len(body) != 5 {
				t.Fatalf("unexpected keys: %v", body)
			}
		})
	}
}

func TestLowDiskAlerts(t *testing.T) {
	clk, h := newClock(), newHook(t, http.StatusOK)
	m := healthMonitor(t, clk, 5, ChromeOK, NewAlerter(h.srv.URL, "app", clk.now))
	m.CheckDisk()
	if got := h.next(t); !strings.Contains(got, "5%") {
		t.Fatalf("alert = %q", got)
	}
	getHealth(t, m)
	h.none(t)

	ok := healthMonitor(t, clk, 50, ChromeOK, NewAlerter(h.srv.URL, "app", clk.now))
	ok.CheckDisk()
	h.none(t)
}

func TestReport(t *testing.T) {
	clk := newClock()
	m := healthMonitor(t, clk, 42, ChromeOK, nil)
	ctx := context.Background()
	now := clk.now().Unix()
	for _, q := range []string{
		`INSERT INTO users (id, email, name, created_at) VALUES (1, 'a@x.test', 'A', 0), (2, 'b@x.test', 'B', 0)`,
		`INSERT INTO pages (id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('p1', 1, 't', 1, 0, 0, ''), ('p2', 1, 't', 1, 0, 0, 'sheet'), ('p3', 1, 't', 1, 0, 0, 'board')`,
	} {
		if _, err := m.o.DB.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.o.DB.ExecContext(ctx, `UPDATE pages SET deleted_at = ? WHERE id = 'p3'`, now); err != nil {
		t.Fatal(err)
	}
	clk.add(90 * time.Minute)
	r, err := m.Report(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if r.Pages != 2 || r.LivePages != 1 || r.Users != 2 || r.DBBytes <= 0 || r.DiskFreePct != 42 || r.Uptime != 90*time.Minute {
		t.Fatalf("report = %+v", r)
	}
}
