package thumbs

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	renderTimeout = 20 * time.Second
	// Bounds Wait after a kill, and the stderr drain, so a stuck child cannot stall Render.
	waitDelay   = 2 * time.Second
	stderrLimit = 4 << 10
	jpegQuality = 80
	// Fallback cap when a Shot sets none; above the largest export cap (PDF 50 MB).
	defaultMaxBytes = 64 << 20
	// A plain desktop Chrome UA: CDNs challenge "HeadlessChrome", and the challenge page would be stored as the thumbnail.
	userAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

// Renderer turns a page URL into JPEG thumbnail bytes.
type Renderer interface {
	Render(ctx context.Context, url string) ([]byte, error)
}

// Shot describes one capture: a PDF print or a PNG screenshot; zero fields fall back to Chrome's or the Chrome struct's defaults.
type Shot struct {
	PDF      bool
	W, H     int
	Scale    float64
	Timeout  time.Duration
	MaxBytes int64
}

// Capturer turns a page URL into raw PNG or PDF bytes.
type Capturer interface {
	Capture(ctx context.Context, url string, s Shot) ([]byte, error)
}

// chrome-headless-shell clamps the scale to 0.5, so 1280x960 CSS px gives a 640x480 image.
var thumbShot = Shot{W: 1280, H: 960, Scale: 0.375, Timeout: renderTimeout, MaxBytes: 16 << 20}

// Chrome renders thumbnails with a headless Chrome binary whose traffic goes through the guard proxy.
type Chrome struct {
	bin       string
	tmpDir    string
	proxyAddr string
	timeout   time.Duration

	pdfTimeout time.Duration
}

// NewChrome returns a renderer running bin with throwaway profiles under tmpDir.
func NewChrome(bin, tmpDir, proxyAddr string) *Chrome {
	return &Chrome{bin: bin, tmpDir: tmpDir, proxyAddr: proxyAddr, timeout: renderTimeout, pdfTimeout: pdfReadTimeout}
}

func (c *Chrome) Render(ctx context.Context, pageURL string) ([]byte, error) {
	s := thumbShot
	s.Timeout = c.timeout
	shot, err := c.Capture(ctx, pageURL, s)
	if err != nil {
		return nil, err
	}
	return toJPEG(shot)
}

// Capture runs Chrome once and returns the PNG screenshot or PDF print unchanged.
func (c *Chrome) Capture(ctx context.Context, pageURL string, s Shot) (out []byte, err error) {
	// Non-http URLs could load local files or parse as flags; the URL is not echoed since it carries a token.
	// Exact about:blank is allowed for Check, which must work without network.
	u, perr := url.Parse(pageURL)
	if perr != nil || (pageURL != "about:blank" && ((u.Scheme != "http" && u.Scheme != "https") || u.Host == "")) {
		return nil, errors.New("chrome: refusing non-http(s) URL")
	}
	profile, err := c.newProfile()
	if err != nil {
		return nil, err
	}
	defer func() {
		if rmErr := removeProfile(profile); rmErr != nil {
			out, err = nil, errors.Join(err, rmErr)
		}
	}()
	outFile := filepath.Join(profile, "shot.png")
	if s.PDF {
		outFile = filepath.Join(profile, "shot.pdf")
	}
	timeout := cmp.Or(s.Timeout, c.timeout)
	maxBytes := cmp.Or(s.MaxBytes, defaultMaxBytes)

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	stderr, runErr, killErr := runGroup(c.command(ctx, profile, chromeArgs(c.proxyAddr, filepath.Join(profile, "data"), outFile, pageURL, s)))
	if runErr != nil {
		if ctx.Err() != nil {
			runErr = ctx.Err()
		}
		return nil, fmt.Errorf("chrome: %w: %s", errors.Join(runErr, killErr), stderr.redacted(pageURL, u))
	}
	if killErr != nil {
		// The screenshot is already complete; a leftover helper is an ops problem, not a failed render.
		log.Printf("thumbs: %v", killErr)
	}
	f, err := os.Open(outFile)
	if err != nil {
		return nil, fmt.Errorf("chrome: no screenshot: %w: %s", err, stderr.redacted(pageURL, u))
	}
	defer f.Close()
	shot, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	switch {
	case err != nil:
		return nil, fmt.Errorf("chrome: read output: %w", err)
	case len(shot) == 0:
		return nil, errors.New("chrome: empty screenshot")
	case int64(len(shot)) > maxBytes:
		// A truncated PNG or PDF would be a corrupt file, so refuse instead.
		return nil, fmt.Errorf("chrome: output over %d bytes", maxBytes)
	}
	return shot, nil
}

func (c *Chrome) newProfile() (string, error) {
	profile, err := os.MkdirTemp(c.tmpDir, "chrome-")
	if err != nil {
		return "", fmt.Errorf("chrome: profile dir: %w", err)
	}
	if err := os.Mkdir(filepath.Join(profile, "tmp"), 0o700); err != nil {
		return "", errors.Join(fmt.Errorf("chrome: tmp dir: %w", err), removeProfile(profile))
	}
	return profile, nil
}

func removeProfile(profile string) error {
	if err := os.RemoveAll(profile); err != nil {
		return fmt.Errorf("chrome: remove profile: %w", err)
	}
	return nil
}

func (c *Chrome) command(ctx context.Context, profile string, args []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.bin, args...)
	// Never inherit the server env: it holds signing keys and other secrets.
	cmd.Env = []string{"HOME=" + profile, "TMPDIR=" + filepath.Join(profile, "tmp"), "PATH=/usr/bin:/bin"}
	cmd.Dir = profile
	return cmd
}

// Check renders about:blank once so a Chrome that cannot start (e.g. no sandbox) is caught at startup.
func (c *Chrome) Check(ctx context.Context) error {
	_, err := c.Render(ctx, "about:blank")
	return err
}

// runGroup runs cmd in its own process group, kills the whole group once it exits, and keeps a stderr tail.
func runGroup(cmd *exec.Cmd) (stderr *tailBuffer, runErr, killErr error) {
	stderr = &tailBuffer{}
	// A pipe we drain ourselves: memory-bounded, and Wait does not block on helpers holding it.
	r, w, err := os.Pipe()
	if err != nil {
		return stderr, fmt.Errorf("stderr pipe: %w", err), nil
	}
	defer r.Close()
	cmd.Stderr = w
	// Own process group so a kill reaches Chrome's helper processes too, not just the browser.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = waitDelay
	err = cmd.Start()
	w.Close()
	if err != nil {
		return stderr, err, nil
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		io.Copy(stderr, r) // A read error just ends the tail early.
	}()
	runErr = cmd.Wait()
	// Helpers can outlive a browser that exited on its own; none may survive into the next render.
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL); err != nil && !errors.Is(err, syscall.ESRCH) {
		killErr = fmt.Errorf("kill process group: %w", err)
	}
	select {
	case <-done:
	case <-time.After(waitDelay):
		// A survivor still holds the pipe; closing our end unblocks the reader.
		r.Close()
		<-done
	}
	return stderr, runErr, killErr
}

func chromeArgs(proxyAddr, profileDir, outFile, pageURL string, s Shot) []string {
	args := []string{"--headless"}
	if s.PDF {
		args = append(args, "--print-to-pdf="+outFile, "--no-pdf-header-footer")
	} else {
		args = append(args, "--screenshot="+outFile)
	}
	if s.W > 0 && s.H > 0 {
		args = append(args, fmt.Sprintf("--window-size=%d,%d", s.W, s.H))
	}
	if s.Scale > 0 {
		args = append(args, "--force-device-scale-factor="+strconv.FormatFloat(s.Scale, 'f', -1, 64))
	}
	args = append(args, "--virtual-time-budget=5000", "--hide-scrollbars")
	return append(append(args, guardArgs(proxyAddr, profileDir)...), pageURL)
}

// guardArgs are the flags every run gets: a throwaway profile, all traffic through proxyAddr, no background services.
func guardArgs(proxyAddr, profileDir string) []string {
	return []string{
		"--user-data-dir=" + profileDir,
		// Keeps site storage (IndexedDB, OPFS, cache) in memory rather than in the profile on disk.
		"--incognito",
		"--user-agent=" + userAgent,
		// All page traffic, loopback included, must go through the guard proxy.
		"--proxy-server=http://" + proxyAddr,
		"--proxy-bypass-list=<-loopback>",
		// QUIC and non-proxied WebRTC UDP would bypass an HTTP proxy.
		"--disable-quic",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp",
		// Speculative DNS lookups would resolve page hosts locally, outside the proxy's checks.
		"--dns-prefetch-disable",
		// No GPU process needed for a screenshot; less attack surface.
		"--disable-gpu",
		// Background fetches (updates, sync, field trials, crash uploads) are traffic we never want.
		"--disable-background-networking",
		"--disable-component-update",
		"--disable-sync",
		"--disable-default-apps",
		"--disable-extensions",
		"--disable-breakpad",
		"--disable-domain-reliability",
		"--disable-client-side-phishing-detection",
		"--disable-features=Translate,MediaRouter,OptimizationHints",
		"--no-pings",
		// Skip first-run UI and its setup work in every throwaway profile.
		"--no-first-run",
		"--no-default-browser-check",
		"--mute-audio",
	}
}

func toJPEG(pngData []byte) ([]byte, error) {
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		return nil, fmt.Errorf("decode screenshot: %w", err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("encode jpeg: %w", err)
	}
	return buf.Bytes(), nil
}

// tailBuffer keeps the last stderrLimit bytes so a chatty page cannot grow memory without bound.
type tailBuffer struct {
	b         []byte
	truncated bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if over := len(t.b) - stderrLimit; over > 0 {
		t.b, t.truncated = t.b[over:], true
	}
	return len(p), nil
}

// redacted returns the tail quoted on one line, with the tokenized URL removed.
func (t *tailBuffer) redacted(pageURL string, u *url.URL) string {
	s := string(t.b)
	if t.truncated {
		// The cut may fall inside the URL, leaving a token fragment no full-string match would catch.
		_, s, _ = strings.Cut(s, "\n")
	}
	s = strings.ReplaceAll(s, pageURL, "<url>")
	// Chrome may print the URL re-encoded; the path and query alone still carry the token.
	for _, part := range []string{u.EscapedPath(), u.Path, u.RawQuery} {
		if len(part) > 1 {
			s = strings.ReplaceAll(s, part, "<url>")
		}
	}
	return strconv.Quote(strings.TrimSpace(s))
}

// errUnavailable marks a preflight failure that may pass later (5xx, 429, network), so the version is not marked failed.
var errUnavailable = errors.New("page unavailable")

// Preflighter is a Renderer that can check, before rendering, that the URL serves the page and not an error.
type Preflighter interface {
	Preflight(ctx context.Context, url string) error
}

var _ Preflighter = (*Chrome)(nil)

// Preflight accepts only a 200 HTML answer via the guard proxy, since Chrome screenshots error pages too; errors omit the URL.
func (c *Chrome) Preflight(ctx context.Context, pageURL string) error {
	client := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(&url.URL{Scheme: "http", Host: c.proxyAddr}), DisableKeepAlives: true},
		Timeout:   c.timeout,
		// A redirect (e.g. to a login or error page) must fail the 200 check, not be followed.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return errors.New("preflight: invalid URL")
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := client.Do(req)
	if err != nil {
		if ue, ok := errors.AsType[*url.Error](err); ok {
			err = ue.Err
		}
		return fmt.Errorf("preflight: %w: %v", errUnavailable, err)
	}
	resp.Body.Close()
	ctype, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	switch {
	case resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests:
		return fmt.Errorf("preflight: %w: status %d", errUnavailable, resp.StatusCode)
	case resp.StatusCode != http.StatusOK:
		return fmt.Errorf("preflight: status %d", resp.StatusCode)
	case ctype != "text/html":
		return fmt.Errorf("preflight: content type %q", ctype)
	}
	return nil
}
