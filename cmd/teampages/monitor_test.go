package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/config"
	"teampages/internal/db"
	"teampages/internal/monitor"
)

func webhook(t *testing.T) (string, chan string) {
	t.Helper()
	msgs := make(chan string, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Text string }
		json.NewDecoder(r.Body).Decode(&body)
		msgs <- body.Text
	}))
	t.Cleanup(srv.Close)
	return srv.URL, msgs
}

func nextAlert(t *testing.T, msgs chan string) string {
	t.Helper()
	select {
	case m := <-msgs:
		return m
	case <-time.After(5 * time.Second):
		t.Fatal("no alert")
		return ""
	}
}

func monitorApp(t *testing.T, edit func(*config.Config)) app {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		AppOrigin: "http://" + appHost, ContentOrigin: "http://" + contentHost, DataDir: dir,
		AdminEmail: "admin@example.com", GoogleClientID: "id", GoogleClientSecret: "secret",
		SigningKey: []byte("0123456789abcdef0123456789abcdef"), SessionTTL: time.Hour,
		ContentTokenTTL: 15 * time.Minute, TrashRetention: time.Hour,
		MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxVersionFiles: 20,
	}
	edit(&cfg)
	d, err := db.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	a, err := newApp(cfg, d, nil)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func healthOf(t *testing.T, a app, host string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	r.Host = host
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	var body map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: %v", w.Body, err)
	}
	return w.Code, body
}

func TestHealthzChromeState(t *testing.T) {
	statfs = func(string) (uint64, uint64, error) { return 50, 100, nil }
	t.Cleanup(func() { statfs = nil })
	off := monitorApp(t, func(*config.Config) {})
	if code, body := healthOf(t, off, "127.0.0.1:18640"); code != http.StatusOK || body["chrome"] != "off" {
		t.Fatalf("chrome off: %d %v", code, body)
	}
	broken := monitorApp(t, func(c *config.Config) { c.Chrome = "/missing/chrome" })
	if code, body := healthOf(t, broken, appHost); code != http.StatusServiceUnavailable || body["chrome"] != "failing" {
		t.Fatalf("chrome check failed: %d %v", code, body)
	}
}

func TestPushConfigAlert(t *testing.T) {
	url, msgs := webhook(t)
	a := monitorApp(t, func(c *config.Config) {
		c.AlertWebhook = url
		c.FCMCredentials = filepath.Join(c.DataDir, "missing-fcm.json")
	})
	got := nextAlert(t, msgs)
	if !strings.Contains(got, "fcm") || strings.Contains(got, "missing-fcm.json") || !strings.HasPrefix(got, "["+appHost+"]") {
		t.Fatalf("alert = %q", got)
	}
	if c := a.mon.Snapshot().Counters[monitor.KindPush]; c.LastErr != "lỗi cấu hình" {
		t.Fatalf("push counter = %+v", c)
	}
}

func TestUncleanExitAlert(t *testing.T) {
	url, msgs := webhook(t)
	a := monitorApp(t, func(c *config.Config) { c.AlertWebhook = url })
	dir := t.TempDir()
	clean, err := markRun(dir, a.mon)
	if err != nil {
		t.Fatal(err)
	}
	clean()
	if _, err := markRun(dir, a.mon); err != nil {
		t.Fatal(err)
	}
	select {
	case m := <-msgs:
		t.Fatalf("alert after clean exit: %q", m)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := markRun(dir, a.mon); err != nil {
		t.Fatal(err)
	}
	if got := nextAlert(t, msgs); !strings.Contains(got, "bất thường") {
		t.Fatalf("alert = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "running")); err != nil {
		t.Fatal(err)
	}
}
