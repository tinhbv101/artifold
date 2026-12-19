package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"teampages/internal/config"
	"teampages/internal/digest"
)

func TestDigestWiring(t *testing.T) {
	a, cfg := newTestApp(t)
	if a.digest == nil || a.digest.Enabled() {
		t.Fatalf("digest = %v, want present and off without SMTP", a.digest)
	}
	ctx := context.Background()
	if err := a.store.AddAllowed(ctx, "an@example.test"); err != nil {
		t.Fatal(err)
	}
	u, err := a.store.UpsertUser(ctx, "an@example.test", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.digest.SetFreq(ctx, u.ID, digest.Daily, time.Now()); err != nil {
		t.Fatal(err)
	}
	maintain(ctx, a, time.Now(), cfg.TrashRetention)
	r := httptest.NewRequest(http.MethodGet, "/digest/unsubscribe/"+digest.UnsubscribeToken(cfg.SigningKey, u.ID, time.Now()), nil)
	r.Host = appHost
	w := httptest.NewRecorder()
	a.handler.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("unsubscribe page = %d", w.Code)
	}
}

func TestDigestOnWithSMTP(t *testing.T) {
	ds := newDigest(config.Config{SMTP: config.SMTP{Host: "smtp.example.test", Port: "587", From: "digest@example.test"}}, nil, nil, nil, nil, nil, nil)
	if !ds.Enabled() {
		t.Fatal("digest off with SMTP configured")
	}
}
