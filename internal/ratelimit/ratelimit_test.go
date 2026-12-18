package ratelimit

import (
	"fmt"
	"net/http/httptest"
	"testing"
	"time"
)

func TestLimiter(t *testing.T) {
	now := time.Unix(1000, 0)
	l := New(3, time.Minute, func() time.Time { return now })
	for i := range 3 {
		if !l.Allow("a") {
			t.Fatalf("hit %d refused", i)
		}
	}
	if l.Allow("a") {
		t.Fatal("4th hit allowed")
	}
	if !l.Allow("b") {
		t.Fatal("other key refused")
	}
	now = now.Add(time.Minute)
	if !l.Allow("a") {
		t.Fatal("refused after the window")
	}
	for i := range 20000 {
		l.Allow(string(rune(i)))
	}
	if n := l.size(); n > maxKeys {
		t.Errorf("keys = %d, want <= %d", n, maxKeys)
	}
}

func TestClientIP(t *testing.T) {
	cases := []struct{ remote, xff, want string }{
		{"203.0.113.9:5000", "198.51.100.1", "203.0.113.9"},
		{"127.0.0.1:5000", "198.51.100.1", "198.51.100.1"},
		{"127.0.0.1:5000", "10.9.9.9, 198.51.100.7", "198.51.100.7"},
		{"172.17.0.2:5000", "198.51.100.1", "198.51.100.1"},
		{"10.0.0.5:5000", "198.51.100.1", "10.0.0.5"},
		{"192.168.1.5:5000", "198.51.100.1", "192.168.1.5"},
		{"[2001:db8:1:2:3::9]:5000", "", "2001:db8:1:2::/64"},
		{"127.0.0.1:5000", "", "127.0.0.1"},
		{"127.0.0.1:5000", "garbage", "127.0.0.1"},
		{"[::1]:5000", "2001:db8::1", "2001:db8::/64"},
		{"[::1]:5000", "2001:db8::ffff:1", "2001:db8::/64"},
	}
	for _, c := range cases {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := ClientIP(r); got != c.want {
			t.Errorf("ClientIP(%s, %q) = %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}

func TestTrustedProxies(t *testing.T) {
	defer SetTrustedProxies(DefaultTrustedProxies)
	p, err := ParsePrefixes(" 10.1.0.0/16, 192.0.2.4 ")
	if err != nil || len(p) != 2 {
		t.Fatalf("ParsePrefixes = %v, %v", p, err)
	}
	if _, err := ParsePrefixes("10.1.0.0/99"); err == nil {
		t.Error("bad prefix accepted")
	}
	SetTrustedProxies(p)
	for remote, want := range map[string]string{"10.1.2.3:1": "198.51.100.1", "192.0.2.4:1": "198.51.100.1", "127.0.0.1:1": "127.0.0.1"} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = remote
		r.Header.Set("X-Forwarded-For", "198.51.100.1")
		if got := ClientIP(r); got != want {
			t.Errorf("ClientIP(%s) = %s, want %s", remote, got, want)
		}
	}
}

func TestPruneEvictsOldest(t *testing.T) {
	now := time.Unix(1000, 0)
	l := New(1, time.Hour, func() time.Time { return now })
	l.Allow("first")
	l.Allow("first")
	for i := range maxKeys {
		now = now.Add(time.Millisecond)
		l.Allow(fmt.Sprint("k", i))
	}
	now = now.Add(time.Millisecond)
	l.Allow("late")
	if l.Allow("late") {
		t.Error("late key over its limit allowed")
	}
	if n := l.size(); n > maxKeys || n < maxKeys*8/10 {
		t.Errorf("keys after prune = %d", n)
	}
	l.mu.Lock()
	_, firstKept := l.hits["first"]
	_, recentKept := l.hits[fmt.Sprint("k", maxKeys-1)]
	l.mu.Unlock()
	if firstKept || !recentKept {
		t.Errorf("prune kept oldest=%v newest=%v", firstKept, recentKept)
	}
}
