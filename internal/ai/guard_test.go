package ai

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
	"time"
)

func resolverOf(m map[string][]string) func(context.Context, string) ([]netip.Addr, error) {
	return func(_ context.Context, host string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, s := range m[host] {
			out = append(out, netip.MustParseAddr(s))
		}
		if len(out) == 0 {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		}
		return out, nil
	}
}

func TestBlockedAddresses(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.16.0.1", "192.168.1.1", "169.254.169.254", "100.64.0.1", "0.0.0.0",
		"::1", "fe80::1", "fc00::1", "fd12::1", "::ffff:127.0.0.1", "::ffff:10.0.0.1", "224.0.0.1", "ff02::1", "::",
		"0.1.2.3", "240.0.0.1", "255.255.255.254", "192.0.0.8", "fec0::1", "::127.0.0.1", "::10.0.0.1",
		"2002:7f00:0001::1", "2002:0a00:0001::1", "64:ff9b::7f00:1", "64:ff9b:1::a00:1"} {
		if !blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s should be blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "1.1.1.1", "2606:4700::1111", "2002:0808:0808::1"} {
		if blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s should be allowed", s)
		}
	}
}

func TestCheckURL(t *testing.T) {
	g := Guard{Resolve: resolverOf(map[string][]string{
		"api.example.test": {"8.8.8.8"}, "inside.example.test": {"10.0.0.5"}, "mixed.example.test": {"8.8.8.8", "127.0.0.1"},
	})}
	ctx := context.Background()
	for raw, ok := range map[string]bool{
		"https://api.example.test/v1":       true,
		"http://api.example.test/v1":        false,
		"https://inside.example.test/v1":    false,
		"https://mixed.example.test/v1":     false,
		"https://127.0.0.1/v1":              false,
		"https://[::1]/v1":                  false,
		"https://user:pw@api.example.test/": false,
		"https://api.example.test/v1?x=1":   false,
		"https://nowhere.example.test/":     false,
		"ftp://api.example.test/":           false,
		"":                                  false,
	} {
		err := g.CheckURL(ctx, raw)
		if (err == nil) != ok {
			t.Errorf("%q: err = %v", raw, err)
		}
		if err != nil && !IsKind(err, KindBlocked) {
			t.Errorf("%q: kind = %v", raw, err)
		}
	}
	allow := Guard{AllowPrivate: true, Resolve: g.Resolve}
	if err := allow.CheckURL(ctx, "https://inside.example.test/v1"); err != nil {
		t.Fatalf("TP_AI_ALLOW_PRIVATE should allow private hosts: %v", err)
	}
	if err := allow.CheckURL(ctx, "http://inside.example.test/v1"); err == nil {
		t.Fatal("https is required even when private hosts are allowed")
	}
}

func TestClientRefusesPrivateAtDialTime(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) }))
	defer srv.Close()
	saveTime := Guard{Resolve: resolverOf(map[string][]string{"rebind.example.test": {"8.8.8.8"}})}
	if err := saveTime.CheckURL(context.Background(), "https://rebind.example.test/v1"); err != nil {
		t.Fatalf("save-time check: %v", err)
	}
	c := Guard{}.Client(2 * time.Second)
	_, err := c.Get(srv.URL)
	if err == nil || !IsKind(mapTransport(context.Background(), err), KindBlocked) {
		t.Fatalf("dial to loopback must be refused at call time, err = %v", err)
	}
	if _, err := (Guard{AllowPrivate: true}).Client(2 * time.Second).Get(srv.URL); err != nil {
		t.Fatalf("allowed client: %v", err)
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest", http.StatusFound)
	}))
	defer srv.Close()
	res, err := Guard{AllowPrivate: true}.Client(2 * time.Second).Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("status = %d", res.StatusCode)
	}
}

func TestKeepLocalBlockedEvenWhenPrivateAllowed(t *testing.T) {
	g := Guard{AllowPrivate: true, KeepLocalBlocked: true}
	ctx := context.Background()
	for _, u := range []string{"https://127.0.0.1/x", "https://[::1]/x", "https://169.254.169.254/latest", "https://[fe80::1]/x", "https://0.0.0.0/x"} {
		if err := g.CheckURL(ctx, u); err == nil {
			t.Errorf("%s allowed", u)
		}
	}
	if err := g.CheckURL(ctx, "https://10.1.2.3/hook"); err != nil {
		t.Errorf("private LAN refused with AllowPrivate: %v", err)
	}
	g.Resolve = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	if err := g.CheckURL(ctx, "https://rebind.example.test/x"); err == nil {
		t.Error("name resolving to loopback allowed")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	if _, err := g.Client(time.Second).Get(srv.URL); err == nil {
		t.Error("client dialled loopback")
	}
}
