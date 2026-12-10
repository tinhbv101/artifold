package thumbs

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"time"
)

const (
	dialTimeout    = 10 * time.Second
	resolveTimeout = 10 * time.Second
	// A render is killed after 20 s, so no legitimate tunnel outlives this.
	tunnelLifetime = 60 * time.Second
)

var errRefused = errors.New("thumbs proxy: target refused")

// Ranges that Go's netip predicates do not cover but can still reach local or internal hosts.
var blockedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("fec0::/10"),
	netip.MustParsePrefix("::ffff:0:0:0/96"),
}

// PublicAddr reports whether a is a public unicast address the renderer may reach.
func PublicAddr(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsValid() || a.Zone() != "" || !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range blockedPrefixes {
		if p.Contains(a) {
			return false
		}
	}
	return true
}

func defaultAllow(ap netip.AddrPort) bool {
	return PublicAddr(ap.Addr()) && (ap.Port() == 80 || ap.Port() == 443)
}

// Proxy is a forward proxy on loopback that only lets traffic reach public addresses.
type Proxy struct {
	ln        net.Listener
	srv       *http.Server
	transport *http.Transport
	resolve   func(ctx context.Context, host string) ([]netip.Addr, error)
	allow     func(netip.AddrPort) bool
	// Per address, so a dead address leaves time to try the next.
	dialTimeout time.Duration
}

// NewProxy starts the proxy on 127.0.0.1 with a random port; nil resolve uses the system resolver.
func NewProxy(resolve func(ctx context.Context, host string) ([]netip.Addr, error)) (*Proxy, error) {
	if resolve == nil {
		resolve = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	p := &Proxy{ln: ln, resolve: resolve, allow: defaultAllow, dialTimeout: dialTimeout}
	p.transport = &http.Transport{
		Proxy:                 nil,
		DialContext:           p.dial,
		DisableCompression:    true,
		ResponseHeaderTimeout: 20 * time.Second,
		IdleConnTimeout:       30 * time.Second,
		MaxIdleConnsPerHost:   4,
	}
	p.srv = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	go p.srv.Serve(ln)
	return p, nil
}

// Addr returns the host:port the proxy listens on.
func (p *Proxy) Addr() string { return p.ln.Addr().String() }

// Close stops the proxy.
func (p *Proxy) Close() error {
	p.transport.CloseIdleConnections()
	return p.srv.Close()
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		p.tunnel(w, r)
		return
	}
	p.forward(w, r)
}

// dial resolves target once, refuses it unless every address passes the check, and dials only checked IPs.
func (p *Proxy) dial(ctx context.Context, _, target string) (net.Conn, error) {
	host, port, err := splitTarget(target)
	if err != nil {
		return nil, err
	}
	addrs, err := p.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	if len(addrs) == 0 {
		return nil, errRefused
	}
	for _, a := range addrs {
		if !p.allow(netip.AddrPortFrom(a, port)) {
			return nil, errRefused
		}
	}
	// Every address is checked already; try them in order, e.g. an AAAA first on a host without an IPv6 route.
	d := net.Dialer{Timeout: p.dialTimeout}
	var errs []error
	for _, a := range addrs {
		c, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(a.Unmap(), port).String())
		if err == nil {
			return c, nil
		}
		errs = append(errs, err)
	}
	return nil, errors.Join(errs...)
}

func (p *Proxy) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if a, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{a}, nil
	}
	if !validHostname(host) {
		return nil, errRefused
	}
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	return p.resolve(ctx, host)
}

// splitTarget parses host:port strictly; odd port spellings are refused rather than normalised.
func splitTarget(target string) (string, uint16, error) {
	host, ps, err := net.SplitHostPort(target)
	if err != nil || host == "" {
		return "", 0, errRefused
	}
	n, err := strconv.Atoi(ps)
	if err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != ps {
		return "", 0, errRefused
	}
	return host, uint16(n), nil
}

// validHostname refuses anything a resolver might read as a numeric IP (0x7f.1, 2130706433, 127.1).
func validHostname(host string) bool {
	host = strings.TrimSuffix(host, ".")
	if host == "" || len(host) > 253 {
		return false
	}
	for _, c := range host {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '.' || c == '_') {
			return false
		}
	}
	// No real TLD starts with a digit, so a numeric last label means an IP in disguise.
	last := host[strings.LastIndexByte(host, '.')+1:]
	return last != "" && (last[0] < '0' || last[0] > '9')
}

func (p *Proxy) tunnel(w http.ResponseWriter, r *http.Request) {
	up, err := p.dial(r.Context(), "tcp", r.URL.Host)
	if err != nil {
		fail(w, err)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		up.Close()
		http.Error(w, "hijack unsupported", http.StatusInternalServerError)
		return
	}
	c, brw, err := hj.Hijack()
	if err != nil {
		up.Close()
		return
	}
	deadline := time.Now().Add(tunnelLifetime)
	c.SetDeadline(deadline)
	up.SetDeadline(deadline)
	if _, err := brw.WriteString("HTTP/1.1 200 Connection established\r\n\r\n"); err != nil || brw.Flush() != nil {
		c.Close()
		up.Close()
		return
	}
	done := make(chan struct{}, 2)
	go func() { io.Copy(up, brw.Reader); done <- struct{}{} }()
	go func() { io.Copy(c, up); done <- struct{}{} }()
	<-done
	c.Close()
	up.Close()
	<-done
}

var hopHeaders = []string{
	"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate",
	"Proxy-Authorization", "Te", "Trailer", "Transfer-Encoding", "Upgrade",
}

func removeHopHeaders(h http.Header) {
	for _, f := range h.Values("Connection") {
		for _, k := range strings.Split(f, ",") {
			h.Del(strings.TrimSpace(k))
		}
	}
	for _, k := range hopHeaders {
		h.Del(k)
	}
}

func (p *Proxy) forward(w http.ResponseWriter, r *http.Request) {
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	removeHopHeaders(out.Header)
	resp, err := p.transport.RoundTrip(out)
	if err != nil {
		fail(w, err)
		return
	}
	defer resp.Body.Close()
	removeHopHeaders(resp.Header)
	for k, vs := range resp.Header {
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

func fail(w http.ResponseWriter, err error) {
	if errors.Is(err, errRefused) {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	http.Error(w, "upstream unavailable", http.StatusBadGateway)
}
