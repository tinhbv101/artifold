package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestOnlyLoopbackAddressesMayBeDialled(t *testing.T) {
	for addr, ok := range map[string]bool{"127.0.0.1:80": true, "[::1]:80": true, "[::ffff:127.0.0.1]:80": true,
		"192.0.2.1:80": false, "10.0.0.1:443": false, "0.0.0.0:80": false, "[2001:db8::1]:443": false, "nonsense": false} {
		if err := loopbackOnly("tcp", addr, nil); (err == nil) != ok {
			t.Errorf("%s: %v", addr, err)
		}
	}
}

func TestRemoteServerIsRefusedUnlessAllowed(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if err := newSite("http://192.0.2.1:9", false).reachable(ctx); !errors.Is(err, errRemote) {
		t.Fatalf("err = %v, want errRemote", err)
	}
	if err := newSite("http://192.0.2.1:9", true).reachable(ctx); err == nil || errors.Is(err, errRemote) {
		t.Fatalf("err = %v, want a plain network error", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	if err := newSite(srv.URL, false).reachable(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestPercentilesAndErrors(t *testing.T) {
	r := newRecorder()
	r.add("op", time.Hour)
	r.record(true)
	for i := 1; i <= 100; i++ {
		r.add("op", time.Duration(i)*time.Millisecond)
	}
	r.fail("op", &statusError{429, ""})
	l := r.result("board", 1, 10*time.Second).Lines[0]
	if l.Count != 100 || l.PerSec != 10 || l.P50 != 51 || l.P95 != 96 || l.P99 != 100 || l.Max != 100 || l.Errors["429"] != 1 {
		t.Fatalf("line = %+v", l)
	}
}

func TestLastMarkFindsTheNewestEdit(t *testing.T) {
	a, b := &member{index: 3}, &member{index: 12}
	old, recent := time.Unix(1700000000, 5), time.Unix(1700000001, 7)
	at, from, ok := lastMark([]byte(`{"ops":[{"text":"` + b.mark(recent) + `"},{"text":"x ` + a.mark(old) + `"}]}`))
	if !ok || from != 12 || !at.Equal(recent) {
		t.Fatalf("got %v from %d, %v", at, from, ok)
	}
}
