package thumbs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPublicAddr(t *testing.T) {
	tests := []struct {
		addr string
		want bool
	}{
		{"198.51.100.1", true},
		{"2001:db8::1", true},
		{"127.0.0.1", false},
		{"::1", false},
		{"10.1.2.3", false},
		{"172.16.0.1", false},
		{"192.168.1.1", false},
		{"169.254.169.254", false},
		{"fe80::1", false},
		{"fd00::1", false},
		{"100.64.0.1", false},
		{"0.0.0.0", false},
		{"::", false},
		{"224.0.0.1", false},
		{"::ffff:127.0.0.1", false},
		{"::ffff:10.0.0.1", false},
		// Extra ranges that can reach local or internal hosts.
		{"0.1.2.3", false},
		{"255.255.255.255", false},
		{"240.0.0.1", false},
		{"::127.0.0.1", false},
		{"64:ff9b::a00:1", false},
		{"2002:a00:1::1", false},
		{"ff02::1", false},
		{"fe80::1%en0", false},
		{"fec0::1", false},
		{"::ffff:0:a00:1", false}, // SIIT form of 10.0.0.1
	}
	for _, tt := range tests {
		if got := PublicAddr(netip.MustParseAddr(tt.addr)); got != tt.want {
			t.Errorf("PublicAddr(%s) = %v, want %v", tt.addr, got, tt.want)
		}
	}
	if PublicAddr(netip.Addr{}) {
		t.Error("PublicAddr(zero Addr) = true, want false")
	}
}

// fakeResolver maps names to fixed addresses and fails the test on any other name.
func fakeResolver(t *testing.T, m map[string][]string) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		addrs, ok := m[host]
		if !ok {
			t.Errorf("unexpected resolve of %q", host)
			return nil, errors.New("no such host")
		}
		out := make([]netip.Addr, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	}
}

func newTestProxy(t *testing.T, resolve func(context.Context, string) ([]netip.Addr, error)) *Proxy {
	t.Helper()
	p, err := NewProxy(resolve)
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	t.Cleanup(func() { p.Close() })
	return p
}

// connect sends a CONNECT for target and returns the response and the open connection.
func connect(t *testing.T, p *Proxy, target string) (*http.Response, net.Conn, *bufio.Reader) {
	t.Helper()
	c, err := net.DialTimeout("tcp", p.Addr(), 5*time.Second)
	if err != nil {
		t.Fatalf("dial proxy: %v", err)
	}
	t.Cleanup(func() { c.Close() })
	c.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	br := bufio.NewReader(c)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		t.Fatalf("read CONNECT response for %s: %v", target, err)
	}
	return resp, c, br
}

func proxyClient(p *Proxy) *http.Client {
	u := &url.URL{Scheme: "http", Host: p.Addr()}
	return &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(u)}, Timeout: 10 * time.Second}
}

func TestProxyRefusesPrivateTargets(t *testing.T) {
	p := newTestProxy(t, fakeResolver(t, map[string][]string{
		"internal.test": {"203.0.113.5", "10.0.0.1"},
		"public.test":   {"203.0.113.5"},
		"empty.test":    {},
		"mapped.test":   {"::ffff:127.0.0.1"},
	}))

	targets := []string{
		"internal.test:443", // mixed public and private: no "first public wins"
		"127.0.0.1:443",
		"[::1]:443",
		"public.test:22",
		"203.0.113.7:22",
		"empty.test:443",
		"mapped.test:443",
		"[::ffff:127.0.0.1]:443",
		"[fe80::1%25en0]:443",
		// Unusual numeric forms some resolvers turn into 127.0.0.1; must never reach the resolver.
		"0x7f.1:443",
		"2130706433:443",
		"017700000001:443",
		"127.1:443",
		"0x7f000001:443",
		"public.test",
		"public.test:0443",
	}
	for _, target := range targets {
		resp, _, _ := connect(t, p, target)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("CONNECT %s: status %d, want 403", target, resp.StatusCode)
		}
	}

	client := proxyClient(p)
	for _, u := range []string{
		"http://127.0.0.1/",
		"http://[::1]/",
		"http://0x7f.1/",
		"http://2130706433/",
		"http://internal.test/",
		"http://public.test:8080/",
	} {
		resp, err := client.Get(u)
		if err != nil {
			t.Errorf("GET %s: %v", u, err)
			continue
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s: status %d, want 403", u, resp.StatusCode)
		}
	}
}

func TestProxyTunnelsPublicTarget(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "hello from "+r.Host)
	}))
	defer srv.Close()
	srvAddr := netip.MustParseAddrPort(srv.Listener.Addr().String())

	// Rebinding resolver: only the first answer per request is the test server; a second lookup would get a refused address.
	var resolves int
	p := newTestProxy(t, func(_ context.Context, host string) ([]netip.Addr, error) {
		resolves++
		if host != "site.test" {
			t.Errorf("unexpected resolve of %q", host)
		}
		if resolves%2 == 1 {
			return []netip.Addr{srvAddr.Addr()}, nil
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
	})
	// The real check refuses loopback and non-80/443 ports; allow only the test server here.
	p.allow = func(ap netip.AddrPort) bool { return ap == srvAddr }

	target := fmt.Sprintf("site.test:%d", srvAddr.Port())
	resp, c, br := connect(t, p, target)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT %s: status %d, want 200", target, resp.StatusCode)
	}
	fmt.Fprintf(c, "GET / HTTP/1.1\r\nHost: site.test\r\nConnection: close\r\n\r\n")
	tunneled, err := http.ReadResponse(br, nil)
	if err != nil {
		t.Fatalf("read tunneled response: %v", err)
	}
	body, _ := io.ReadAll(tunneled.Body)
	tunneled.Body.Close()
	if string(body) != "hello from site.test" {
		t.Errorf("tunneled body = %q", body)
	}
	if resolves != 1 {
		t.Errorf("CONNECT resolved %d times, want 1", resolves)
	}
	resolves = 0

	resp2, err := proxyClient(p).Get("http://" + target + "/")
	if err != nil {
		t.Fatalf("GET via proxy: %v", err)
	}
	body, _ = io.ReadAll(resp2.Body)
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusOK || !strings.HasPrefix(string(body), "hello from site.test") {
		t.Errorf("GET via proxy: status %d body %q", resp2.StatusCode, body)
	}
	if resolves != 1 {
		t.Errorf("GET resolved %d times, want 1", resolves)
	}
}

func TestProxyTriesNextAddress(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "ok")
	}))
	defer srv.Close()
	srvAddr := netip.MustParseAddrPort(srv.Listener.Addr().String())
	dead := netip.MustParseAddr("192.0.2.1") // TEST-NET-1: never answers
	p := newTestProxy(t, func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{dead, srvAddr.Addr()}, nil
	})
	p.allow = func(ap netip.AddrPort) bool { return ap == srvAddr || ap.Addr() == dead }
	p.dialTimeout = 200 * time.Millisecond

	resp, err := proxyClient(p).Get(fmt.Sprintf("http://site.test:%d/", srvAddr.Port()))
	if err != nil {
		t.Fatalf("GET via proxy: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(body) != "ok" {
		t.Errorf("status %d body %q, want the second address to answer", resp.StatusCode, body)
	}
}

func TestDefaultAllow(t *testing.T) {
	pub := netip.MustParseAddr("198.51.100.1")
	if !defaultAllow(netip.AddrPortFrom(pub, 443)) {
		t.Error("defaultAllow(public:443) = false, want true")
	}
	if defaultAllow(netip.AddrPortFrom(pub, 22)) {
		t.Error("defaultAllow(public:22) = true, want false")
	}
}

func TestProxyAddrIsLoopback(t *testing.T) {
	p := newTestProxy(t, nil)
	ap, err := netip.ParseAddrPort(p.Addr())
	if err != nil || !ap.Addr().IsLoopback() {
		t.Errorf("Addr() = %q, want a loopback address", p.Addr())
	}
}
