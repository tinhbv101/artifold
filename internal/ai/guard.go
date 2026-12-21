package ai

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"syscall"
	"time"
)

var extraBlocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
}

var sixToFour = netip.MustParsePrefix("2002::/16")

func blocked(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return true
	}
	for _, p := range extraBlocked {
		if p.Contains(a) {
			return true
		}
	}
	if b := a.As16(); sixToFour.Contains(a) {
		return blocked(netip.AddrFrom4([4]byte{b[2], b[3], b[4], b[5]}))
	}
	return false
}

// Guard keeps provider calls off private networks unless AllowPrivate (TP_AI_ALLOW_PRIVATE=1) is set.
type Guard struct {
	AllowPrivate bool
	// KeepLocalBlocked refuses loopback, link-local (cloud metadata) and unspecified addresses even with AllowPrivate.
	KeepLocalBlocked bool
	Resolve          func(ctx context.Context, host string) ([]netip.Addr, error)
}

var localOnly = netip.MustParsePrefix("0.0.0.0/8")

func (g Guard) refused(a netip.Addr) bool {
	if !g.AllowPrivate {
		return blocked(a)
	}
	a = a.Unmap()
	return g.KeepLocalBlocked && (a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsLinkLocalMulticast() || a.IsUnspecified() || localOnly.Contains(a))
}

func (g Guard) resolve(ctx context.Context, host string) ([]netip.Addr, error) {
	if g.Resolve != nil {
		return g.Resolve(ctx, host)
	}
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

// CheckURL validates a custom base URL at save time: https, no credentials or query, and every address public.
func (g Guard) CheckURL(ctx context.Context, raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return blockedErr("Địa chỉ phải là https://máy-chủ/đường-dẫn, không kèm tài khoản hay tham số.")
	}
	if g.AllowPrivate && !g.KeepLocalBlocked {
		return nil
	}
	host := u.Hostname()
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
	} else if addrs, err = g.resolve(ctx, host); err != nil || len(addrs) == 0 {
		return blockedErr("Không phân giải được tên máy chủ này.")
	}
	for _, a := range addrs {
		if g.refused(a) {
			return blockedErr("Máy chủ này nằm trong mạng nội bộ nên không được phép.")
		}
	}
	return nil
}

// Client checks the address actually dialled, so DNS rebinding and redirects cannot reach a private host.
func (g Guard) Client(timeout time.Duration) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil || g.refused(ap.Addr()) {
			return blockedErr("")
		}
		return nil
	}}
	tr := &http.Transport{
		Proxy:                 nil,
		DialContext:           d.DialContext,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		MaxIdleConns:          20,
		IdleConnTimeout:       90 * time.Second,
		ForceAttemptHTTP2:     true,
	}
	return &http.Client{
		Transport:     tr,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}
