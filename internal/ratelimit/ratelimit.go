package ratelimit

import (
	"maps"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const maxKeys = 10_000

type window struct {
	start time.Time
	n     int
}

type Limiter struct {
	mu    sync.Mutex
	max   int
	every time.Duration
	now   func() time.Time
	hits  map[string]*window
}

func New(max int, every time.Duration, now func() time.Time) *Limiter {
	return &Limiter{max: max, every: every, now: now, hits: map[string]*window{}}
}

func (l *Limiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.hits[key]
	if w == nil || now.Sub(w.start) >= l.every || now.Before(w.start) {
		if w == nil && len(l.hits) >= maxKeys {
			l.prune(now)
		}
		w = &window{start: now}
		l.hits[key] = w
	}
	w.n++
	return w.n <= l.max
}

// Spent reports whether key has used up its window without counting a hit.
func (l *Limiter) Spent(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	w := l.hits[key]
	return w != nil && now.Sub(w.start) < l.every && !now.Before(w.start) && w.n >= l.max
}

func (l *Limiter) prune(now time.Time) {
	for k, w := range l.hits {
		if now.Sub(w.start) >= l.every {
			delete(l.hits, k)
		}
	}
	if len(l.hits) < maxKeys {
		return
	}
	keys := slices.SortedFunc(maps.Keys(l.hits), func(a, b string) int { return l.hits[a].start.Compare(l.hits[b].start) })
	for _, k := range keys[:len(keys)/10+1] {
		delete(l.hits, k)
	}
}

func (l *Limiter) size() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.hits)
}

// DefaultTrustedProxies are the peers whose X-Forwarded-For is believed: loopback and the Docker bridge range.
var DefaultTrustedProxies = []netip.Prefix{
	netip.MustParsePrefix("127.0.0.0/8"),
	netip.MustParsePrefix("::1/128"),
	netip.MustParsePrefix("172.16.0.0/12"),
}

var trusted atomic.Pointer[[]netip.Prefix]

// SetTrustedProxies replaces the peers whose X-Forwarded-For header ClientIP believes.
func SetTrustedProxies(p []netip.Prefix) { trusted.Store(&p) }

// ParsePrefixes reads a comma-separated list of CIDRs or single addresses.
func ParsePrefixes(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(s, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if a, err := netip.ParseAddr(f); err == nil {
			out = append(out, netip.PrefixFrom(a, a.BitLen()))
			continue
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			return nil, err
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

func isTrusted(a netip.Addr) bool {
	list := DefaultTrustedProxies
	if p := trusted.Load(); p != nil {
		list = *p
	}
	return slices.ContainsFunc(list, func(p netip.Prefix) bool { return p.Contains(a.Unmap()) })
}

// ClientIP returns the rate-limit key of the request's client: its address, or its /64 for IPv6,
// read from the right-most X-Forwarded-For entry only when the peer is a trusted proxy.
func ClientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	client := peer
	if xff := r.Header.Values("X-Forwarded-For"); isTrusted(peer) && len(xff) > 0 {
		entries := strings.Split(xff[len(xff)-1], ",")
		if last, err := netip.ParseAddr(strings.TrimSpace(entries[len(entries)-1])); err == nil {
			client = last
		}
	}
	return clientKey(client)
}

func clientKey(a netip.Addr) string {
	a = a.Unmap()
	if a.Is6() && !a.IsLoopback() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}
