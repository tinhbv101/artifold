package thumbs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func writeScript(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "fake-chrome")
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChromeArgs(t *testing.T) {
	url := "https://pages.example.test/a"
	args := chromeArgs("127.0.0.1:4567", "/p/prof", "/p/out.png", url, thumbShot)
	for _, want := range []string{
		"--headless",
		"--screenshot=/p/out.png",
		"--window-size=1280,960",
		"--force-device-scale-factor=0.375",
		"--virtual-time-budget=5000",
		"--hide-scrollbars",
		"--proxy-server=http://127.0.0.1:4567",
		"--proxy-bypass-list=<-loopback>",
		"--disable-quic",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		"--user-data-dir=/p/prof",
		"--incognito",
		"--user-agent=" + userAgent,
	} {
		if !slices.Contains(args, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, a := range args {
		if strings.Contains(a, "no-sandbox") || strings.Contains(a, "disable-setuid-sandbox") {
			t.Errorf("sandbox-disabling flag %q", a)
		}
	}
	if ua := strings.ToLower(userAgent); !strings.HasPrefix(ua, "mozilla/5.0") || strings.Contains(ua, "headless") || strings.Contains(ua, "artifold") || strings.Contains(ua, "teampages") {
		t.Errorf("user agent %q", userAgent)
	}
	if args[len(args)-1] != url {
		t.Errorf("last arg = %q, want URL", args[len(args)-1])
	}
}

func TestToJPEG(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 480, 360))); err != nil {
		t.Fatal(err)
	}
	out, err := toJPEG(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 480, 360) {
		t.Errorf("bounds = %v", img.Bounds())
	}
	if _, err := toJPEG([]byte("not a png")); err == nil {
		t.Error("garbage input: want error")
	}
}

func TestChromeKillsHungProcess(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	tmp := t.TempDir()
	c := NewChrome(writeScript(t, "sleep 60 & echo $! > '"+pidFile+"'; wait"), tmp, "127.0.0.1:1")
	// Not 200 ms: a fresh script can take ~300 ms to start on macOS, before it records the child pid.
	c.timeout = time.Second
	start := time.Now()
	if _, err := c.Render(context.Background(), "https://pages.example.test/"); err == nil {
		t.Fatal("want error")
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Render took %v", d)
	}
	assertProcessGone(t, pidFile)
	assertEmptyDir(t, tmp)
}

func TestChromeEnvIsMinimal(t *testing.T) {
	t.Setenv("TP_SIGNING_KEY", "secret")
	envFile := filepath.Join(t.TempDir(), "env.txt")
	tmp := t.TempDir()
	c := NewChrome(writeScript(t, "env > '"+envFile+"'"), tmp, "127.0.0.1:1")
	// The fake writes no screenshot, so the render itself fails.
	if _, err := c.Render(context.Background(), "https://pages.example.test/"); err == nil {
		t.Error("missing screenshot: want error")
	}
	raw, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	var home string
	for _, kv := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.HasPrefix(kv, "TP_") {
			t.Errorf("leaked %q", kv)
		}
		if h, ok := strings.CutPrefix(kv, "HOME="); ok {
			home = h
		}
	}
	if !strings.HasPrefix(home, tmp+string(filepath.Separator)+"chrome-") {
		t.Errorf("HOME = %q, want inside a chrome- profile dir under %q", home, tmp)
	}
	assertEmptyDir(t, tmp)
}

func TestChromeRenderSuccess(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 480, 360))); err != nil {
		t.Fatal(err)
	}
	pngFile := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(pngFile, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	// Copy the fixture to the path given in --screenshot=.
	script := `for a in "$@"; do case "$a" in --screenshot=*) cp '` + pngFile + `' "${a#--screenshot=}";; esac; done`
	tmp := t.TempDir()
	c := NewChrome(writeScript(t, script), tmp, "127.0.0.1:1")
	out, err := c.Render(context.Background(), "https://pages.example.test/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
		t.Fatalf("not a JPEG: %v", err)
	}
	assertEmptyDir(t, tmp)
}

func TestChromeErrorIncludesStderr(t *testing.T) {
	c := NewChrome(writeScript(t, "echo boom-detail >&2; exit 3"), t.TempDir(), "127.0.0.1:1")
	_, err := c.Render(context.Background(), "https://pages.example.test/")
	if err == nil || !strings.Contains(err.Error(), "boom-detail") {
		t.Fatalf("err = %v, want stderr in message", err)
	}
}

func TestChromeRejectsNonHTTPURL(t *testing.T) {
	c := NewChrome(writeScript(t, "exit 0"), t.TempDir(), "127.0.0.1:1")
	for _, u := range []string{"file:///etc/passwd", "--no-sandbox", "javascript:alert(1)"} {
		if _, err := c.Render(context.Background(), u); err == nil {
			t.Errorf("%q: want error", u)
		}
	}
}

func assertEmptyDir(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 0 {
		t.Errorf("%s not cleaned up: %d entries left", dir, len(ents))
	}
}

func writePNG(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 480, 360))); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "shot.png")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestChromeKillsLeftoverChildrenOnSuccess(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "pid")
	// Like a Chrome helper outliving the browser while still holding stderr.
	script := `sleep 60 & echo $! > '` + pidFile + `'
for a in "$@"; do case "$a" in --screenshot=*) cp '` + writePNG(t) + `' "${a#--screenshot=}";; esac; done
exit 0`
	tmp := t.TempDir()
	c := NewChrome(writeScript(t, script), tmp, "127.0.0.1:1")
	start := time.Now()
	if _, err := c.Render(context.Background(), "https://pages.example.test/"); err != nil {
		t.Fatalf("Render: %v", err)
	}
	// Well under the 2 s WaitDelay a held stderr would cost, with slack for slow script start-up.
	if d := time.Since(start); d > 1500*time.Millisecond {
		t.Errorf("Render took %v", d)
	}
	assertProcessGone(t, pidFile)
	assertEmptyDir(t, tmp)
}

func TestChromeErrorRedactsURL(t *testing.T) {
	u := "https://pages.example.test/t/SECRETTOKEN/index.html?sig=SECRETSIG"
	c := NewChrome(writeScript(t, `for a in "$@"; do last="$a"; done; echo "failed to load $last" >&2; exit 1`), t.TempDir(), "127.0.0.1:1")
	_, err := c.Render(context.Background(), u)
	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error leaks token: %v", err)
	}
	if !strings.Contains(err.Error(), "failed to load <url>") {
		t.Errorf("err = %v, want redacted stderr", err)
	}
}

func TestChromeErrorIsOneLine(t *testing.T) {
	c := NewChrome(writeScript(t, `printf 'a\nforged log line\n' >&2; exit 1`), t.TempDir(), "127.0.0.1:1")
	_, err := c.Render(context.Background(), "https://pages.example.test/")
	if err == nil || strings.Contains(err.Error(), "\n") {
		t.Errorf("err = %q, want one line", err)
	}
}

func assertProcessGone(t *testing.T, pidFile string) {
	t.Helper()
	raw, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	// The orphan is reaped by init asynchronously after the kill.
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			syscall.Kill(pid, syscall.SIGKILL)
			t.Fatalf("child %d still alive after Render", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestChromeStderrFloodIsBounded(t *testing.T) {
	// ~10 MB of stderr, then a size probe of the profile dir, then the screenshot.
	duFile := filepath.Join(t.TempDir(), "du")
	script := `head -c 10485760 /dev/zero | tr '\0' x >&2
du -sk . > '` + duFile + `'
for a in "$@"; do case "$a" in --screenshot=*) cp '` + writePNG(t) + `' "${a#--screenshot=}";; esac; done`
	tmp := t.TempDir()
	c := NewChrome(writeScript(t, script), tmp, "127.0.0.1:1")
	if _, err := c.Render(context.Background(), "https://pages.example.test/"); err != nil {
		t.Fatalf("Render: %v", err)
	}
	raw, err := os.ReadFile(duFile)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := strconv.Atoi(strings.Fields(string(raw))[0])
	if err != nil {
		t.Fatal(err)
	}
	if kb > 512 {
		t.Errorf("profile dir held %d KB after a stderr flood; stderr must not go to disk", kb)
	}
	assertEmptyDir(t, tmp)
}

func TestChromeErrorTailIsBounded(t *testing.T) {
	c := NewChrome(writeScript(t, `head -c 1048576 /dev/zero | tr '\0' x >&2; exit 1`), t.TempDir(), "127.0.0.1:1")
	_, err := c.Render(context.Background(), "https://pages.example.test/")
	if err == nil {
		t.Fatal("want error")
	}
	if n := len(err.Error()); n > stderrLimit+256 {
		t.Errorf("error is %d bytes, want about %d at most", n, stderrLimit)
	}
}

func TestChromeErrorRedactsURLCutByTail(t *testing.T) {
	u := "https://pages.example.test/t/SECRETTOKEN/index.html"
	// The URL sits so the 4 KB tail starts inside it, leaving only a token fragment.
	script := `for a in "$@"; do last="$a"; done
printf '%s' "$last" >&2
head -c ` + strconv.Itoa(stderrLimit-30) + ` /dev/zero | tr '\0' x >&2
printf '\nlast line\n' >&2; exit 1`
	c := NewChrome(writeScript(t, script), t.TempDir(), "127.0.0.1:1")
	_, err := c.Render(context.Background(), u)
	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), "TOKEN") || strings.Contains(err.Error(), "index.html") {
		t.Errorf("error leaks a URL fragment: %.200s", err)
	}
	if !strings.Contains(err.Error(), "last line") {
		t.Errorf("err = %.200s, want the last stderr line kept", err)
	}
}

func TestChromeCheck(t *testing.T) {
	pngFile := writePNG(t)
	argsFile := filepath.Join(t.TempDir(), "args")
	script := `printf '%s\n' "$@" > '` + argsFile + `'; for a in "$@"; do case "$a" in --screenshot=*) cp '` + pngFile + `' "${a#--screenshot=}";; esac; done`
	if err := NewChrome(writeScript(t, script), t.TempDir(), "127.0.0.1:1").Check(context.Background()); err != nil {
		t.Fatalf("Check: %v", err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(args)), "\n")
	if lines[len(lines)-1] != "about:blank" || !slices.Contains(lines, "--proxy-server=http://127.0.0.1:1") {
		t.Errorf("args = %q", lines)
	}
	if err := NewChrome(writeScript(t, "exit 1"), t.TempDir(), "127.0.0.1:1").Check(context.Background()); err == nil {
		t.Error("Check with failing binary: want error")
	}
}

func TestChromeRejectsOtherAboutURLs(t *testing.T) {
	c := NewChrome(writeScript(t, "exit 0"), t.TempDir(), "127.0.0.1:1")
	for _, u := range []string{"about:blank#x", "about:srcdoc", "about:blank?x", "ABOUT:BLANK"} {
		if _, err := c.Render(context.Background(), u); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("%q: err = %v, want refusal", u, err)
		}
	}
}

func TestChromePreflight(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.UserAgent() != userAgent {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch strings.Split(r.URL.Path, "/")[1] {
		case "ok":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			io.WriteString(w, "<p>hi</p>")
		case "plain":
			w.Header().Set("Content-Type", "text/plain")
		case "redirect":
			http.Redirect(w, r, "/ok/", http.StatusFound)
		case "down":
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvAddr := netip.MustParseAddrPort(srv.Listener.Addr().String())
	p := newTestProxy(t, fakeResolver(t, map[string][]string{"pages.example.test": {srvAddr.Addr().String()}}))
	p.allow = func(ap netip.AddrPort) bool { return ap == srvAddr }
	c := NewChrome("", t.TempDir(), p.Addr())
	base := fmt.Sprintf("http://pages.example.test:%d/", srvAddr.Port())
	const secret = "SECRET-TOKEN"

	for _, tc := range []struct {
		path      string
		ok        bool
		transient bool
	}{
		{"ok", true, false},
		{"plain", false, false},
		{"redirect", false, false},
		{"missing", false, false},
		{"down", false, true},
	} {
		err := c.Preflight(context.Background(), base+tc.path+"/"+secret+"/index.html")
		if (err == nil) != tc.ok || errors.Is(err, errUnavailable) != tc.transient {
			t.Errorf("%s: err = %v, want ok=%v transient=%v", tc.path, err, tc.ok, tc.transient)
		}
		if err != nil && strings.Contains(err.Error(), secret) {
			t.Errorf("%s: error leaks the URL: %v", tc.path, err)
		}
	}

	// The proxy itself unreachable is a network error: transient, and the URL stays out of the error.
	err := NewChrome("", t.TempDir(), "127.0.0.1:1").Preflight(context.Background(), base+"ok/"+secret+"/index.html")
	if !errors.Is(err, errUnavailable) || strings.Contains(err.Error(), secret) {
		t.Errorf("unreachable proxy: err = %v", err)
	}
}

// captureScript records its args and copies fixture to the --screenshot= or --print-to-pdf= path.
func captureScript(t *testing.T, fixture string) (bin, argsFile string) {
	t.Helper()
	argsFile = filepath.Join(t.TempDir(), "args")
	bin = writeScript(t, `printf '%s\n' "$@" > '`+argsFile+`'
for a in "$@"; do case "$a" in --screenshot=*) cp '`+fixture+`' "${a#--screenshot=}";; --print-to-pdf=*) cp '`+fixture+`' "${a#--print-to-pdf=}";; esac; done`)
	return bin, argsFile
}

func readArgs(t *testing.T, argsFile string) []string {
	t.Helper()
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

func hasPrefix(args []string, prefix string) bool {
	return slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, prefix) })
}

func TestCapturePDFArgs(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "in.pdf")
	want := []byte("%PDF-1.4 fake")
	if err := os.WriteFile(fixture, want, 0o644); err != nil {
		t.Fatal(err)
	}
	bin, argsFile := captureScript(t, fixture)
	tmp := t.TempDir()
	out, err := NewChrome(bin, tmp, "127.0.0.1:1").Capture(context.Background(), "https://pages.example.test/", Shot{PDF: true})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, want) {
		t.Errorf("out = %q, want %q", out, want)
	}
	args := readArgs(t, argsFile)
	if !hasPrefix(args, "--print-to-pdf=") || !slices.Contains(args, "--no-pdf-header-footer") {
		t.Errorf("args = %q, want PDF flags", args)
	}
	if hasPrefix(args, "--screenshot") || hasPrefix(args, "--window-size") || hasPrefix(args, "--force-device-scale-factor") {
		t.Errorf("args = %q, want no screenshot/size flags", args)
	}
	if !slices.Contains(args, "--proxy-server=http://127.0.0.1:1") {
		t.Errorf("args = %q, want proxy", args)
	}
	assertEmptyDir(t, tmp)
}

func TestCapturePNGArgs(t *testing.T) {
	fixture := writePNG(t)
	want, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	bin, argsFile := captureScript(t, fixture)
	tmp := t.TempDir()
	out, err := NewChrome(bin, tmp, "127.0.0.1:1").Capture(context.Background(), "https://pages.example.test/", Shot{W: 1600, H: 1000, Scale: 2})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(out, want) {
		t.Error("PNG bytes changed")
	}
	args := readArgs(t, argsFile)
	for _, a := range []string{"--window-size=1600,1000", "--force-device-scale-factor=2"} {
		if !slices.Contains(args, a) {
			t.Errorf("missing %q in %q", a, args)
		}
	}
	if !hasPrefix(args, "--screenshot=") || hasPrefix(args, "--print-to-pdf") {
		t.Errorf("args = %q, want screenshot only", args)
	}
	assertEmptyDir(t, tmp)
}

func TestCaptureTooLarge(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "big")
	if err := os.WriteFile(fixture, bytes.Repeat([]byte("x"), 101), 0o644); err != nil {
		t.Fatal(err)
	}
	bin, _ := captureScript(t, fixture)
	tmp := t.TempDir()
	out, err := NewChrome(bin, tmp, "127.0.0.1:1").Capture(context.Background(), "https://pages.example.test/", Shot{PDF: true, MaxBytes: 100})
	if err == nil || out != nil {
		t.Errorf("out = %d bytes, err = %v; want error and no bytes", len(out), err)
	}
	assertEmptyDir(t, tmp)
}

func TestCaptureTimeout(t *testing.T) {
	tmp := t.TempDir()
	c := NewChrome(writeScript(t, "sleep 60 & wait"), tmp, "127.0.0.1:1")
	start := time.Now()
	if _, err := c.Capture(context.Background(), "https://pages.example.test/", Shot{PDF: true, Timeout: time.Second}); err == nil {
		t.Fatal("want error")
	}
	if d := time.Since(start); d > time.Second+waitDelay {
		t.Errorf("Capture took %v", d)
	}
	assertEmptyDir(t, tmp)
}

func TestCaptureRejectsNonHTTPURL(t *testing.T) {
	c := NewChrome(writeScript(t, "exit 0"), t.TempDir(), "127.0.0.1:1")
	if _, err := c.Capture(context.Background(), "file:///etc/passwd", Shot{PDF: true}); err == nil {
		t.Error("want error")
	}
}
