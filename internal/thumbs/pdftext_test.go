package thumbs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func opener(b []byte) func() (io.ReadCloser, error) {
	return func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }
}

func TestReadRealPDFs(t *testing.T) {
	bin, dir := os.Getenv("TP_TEST_CHROME"), os.Getenv("TP_TEST_PDFS")
	if bin == "" || dir == "" {
		t.Skip("set TP_TEST_CHROME and TP_TEST_PDFS")
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.pdf"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no PDFs in %s: %v", dir, err)
	}
	c := NewChrome(bin, t.TempDir(), "127.0.0.1:1")
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		pages, err := c.ReadPDF(context.Background(), opener(b))
		text := strings.Join(pages, "\f")
		t.Logf("%s: %d bytes, %d pages, %d chars, %v, err %v\n%.300s", filepath.Base(f), len(b), len(pages), len(text), time.Since(start).Round(time.Millisecond), err, text)
	}
}

func deskGet(t *testing.T, d *pdfDesk, method, target string) *http.Response {
	t.Helper()
	proxy, _ := url.Parse("http://" + d.addr())
	client := &http.Client{Transport: &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return proxy, nil }}, Timeout: 5 * time.Second}
	defer client.CloseIdleConnections()
	req, err := http.NewRequest(method, target, strings.NewReader(`{"pages":["x"]}`))
	if err != nil {
		t.Fatal(err)
	}
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { res.Body.Close() })
	return res
}

func TestPDFDeskServesOneFileOnce(t *testing.T) {
	d, err := newPDFDesk(opener([]byte("%PDF-secret")))
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	other, err := newPDFDesk(opener([]byte("%PDF-other")))
	if err != nil {
		t.Fatal(err)
	}
	defer other.close()
	for _, target := range []string{"http://pdf.invalid/raw", "http://pdf.invalid/wrong/raw", d.url() + "../raw", d.url() + "favicon.ico",
		strings.Replace(d.url(), "pdf.invalid", "127.0.0.1", 1) + "raw", strings.Replace(d.url(), "pdf.invalid", "example.test", 1) + "raw", other.url() + "raw"} {
		if res := deskGet(t, d, http.MethodGet, target); res.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s = %d", target, res.StatusCode)
		}
	}
	direct, err := http.Get("http://" + d.addr() + d.page.Path + "raw")
	if err != nil {
		t.Fatal(err)
	}
	direct.Body.Close()
	if direct.StatusCode != http.StatusForbidden {
		t.Errorf("request without the proxy = %d", direct.StatusCode)
	}
	if res := deskGet(t, d, http.MethodPost, d.url()+"raw"); res.StatusCode != http.StatusForbidden {
		t.Errorf("POST raw = %d", res.StatusCode)
	}
	res := deskGet(t, d, http.MethodGet, d.url()+"raw")
	if b, _ := io.ReadAll(res.Body); res.StatusCode != http.StatusOK || string(b) != "%PDF-secret" {
		t.Errorf("first read = %d %q", res.StatusCode, b)
	}
	if res := deskGet(t, d, http.MethodGet, d.url()+"raw"); res.StatusCode != http.StatusForbidden {
		t.Errorf("second read = %d", res.StatusCode)
	}
	if res := deskGet(t, d, http.MethodPost, d.url()+"done"); res.StatusCode != http.StatusNoContent {
		t.Errorf("answer = %d", res.StatusCode)
	}
	if res := deskGet(t, d, http.MethodPost, d.url()+"done"); res.StatusCode != http.StatusForbidden {
		t.Errorf("second answer = %d", res.StatusCode)
	}
}

func TestPDFDeskRefusesTunnels(t *testing.T) {
	d, err := newPDFDesk(opener(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	proxy, _ := url.Parse("http://" + d.addr())
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}, Timeout: 5 * time.Second}
	if res, err := client.Get("https://example.test/"); err == nil {
		res.Body.Close()
		t.Fatal("tunnel allowed")
	}
}

func TestPDFDeskCapsTheAnswer(t *testing.T) {
	d, err := newPDFDesk(opener(nil))
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	proxy, _ := url.Parse("http://" + d.addr())
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}}
	res, err := client.Post(d.url()+"done", "", strings.NewReader(`{"pages":["`+strings.Repeat("x", pdfMaxAnswer)+`"]}`))
	if err == nil {
		res.Body.Close()
	}
	if a, _ := d.result(); a == nil || a.Error == "" || len(a.Pages) != 0 {
		t.Fatalf("answer over the cap kept: %+v", a != nil)
	}
}

func fakeReader(t *testing.T, body string, timeout time.Duration) *Chrome {
	t.Helper()
	c := NewChrome(writeScript(t, `for a; do case "$a" in --proxy-server=*) export http_proxy="${a#--proxy-server=}";; esac; u="$a"; done
get() { /usr/bin/curl -s --noproxy '' "$@"; }
`+body), t.TempDir(), "127.0.0.1:1")
	c.pdfTimeout = timeout
	return c
}

func TestReadPDFOutcomes(t *testing.T) {
	for _, tt := range []struct {
		name, script string
		want         error
		pages        int
	}{
		{"text", `get "${u}raw" >/dev/null; get -d '{"pages":["một","hai"]}' "${u}done"; sleep 30`, nil, 2},
		{"refused by pdf.js", `get "${u}raw" >/dev/null; get -d '{"error":"PasswordException"}' "${u}done"`, ErrPDFUnreadable, 0},
		{"crash after taking the file", `get "${u}raw" >/dev/null; exit 1`, ErrPDFNoAnswer, 0},
		{"too slow", `get "${u}raw" >/dev/null; sleep 30`, ErrPDFNoAnswer, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := fakeReader(t, tt.script, 2*time.Second)
			start := time.Now()
			pages, err := c.ReadPDF(context.Background(), opener([]byte("%PDF")))
			if !errors.Is(err, tt.want) || (tt.want == nil && err != nil) || len(pages) != tt.pages {
				t.Fatalf("got %q, %v", pages, err)
			}
			if time.Since(start) > 10*time.Second {
				t.Errorf("took %v", time.Since(start))
			}
			assertEmptyDir(t, c.tmpDir)
		})
	}
	c := fakeReader(t, `echo broken >&2; exit 1`, 2*time.Second)
	if _, err := c.ReadPDF(context.Background(), opener(nil)); err == nil || errors.Is(err, ErrPDFUnreadable) || errors.Is(err, ErrPDFNoAnswer) {
		t.Fatalf("a Chrome that never starts blames the file: %v", err)
	}
}

type slotRenderer struct {
	running, most atomic.Int32
	reads         atomic.Int32
}

func (r *slotRenderer) use() {
	r.most.Store(max(r.most.Load(), r.running.Add(1)))
	time.Sleep(20 * time.Millisecond)
	r.running.Add(-1)
}

func (r *slotRenderer) Render(context.Context, string) ([]byte, error) {
	r.use()
	return []byte("jpeg"), nil
}

func (r *slotRenderer) ReadPDF(context.Context, func() (io.ReadCloser, error)) ([]string, error) {
	r.use()
	r.reads.Add(1)
	return nil, nil
}

func TestPDFReadsShareThePreviewSlot(t *testing.T) {
	r := &slotRenderer{}
	ids := []string{"a", "b", "c", "d", "e"}
	s, dir := newLiveService(t, r, time.Hour, liveFrameURL, ids...)
	if !s.ReadsPDF() {
		t.Fatal("ReadsPDF = false")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 10 {
			s.ReadPDF(context.Background(), nil)
		}
	}()
	for _, id := range ids {
		s.EnqueueLiveNow(id)
	}
	for _, id := range ids {
		waitFor(t, "preview of "+id, func() bool { _, err := os.Stat(LivePath(dir, id)); return err == nil })
	}
	if n := r.reads.Load(); n > 8 {
		t.Errorf("%d files were read before 5 previews were done", n)
	}
	<-done
	if n := r.most.Load(); n != 1 {
		t.Errorf("%d Chrome runs at once", n)
	}
	if off := NewService(dir, nil, ctxFrameURL); off.ReadsPDF() {
		t.Error("ReadsPDF without Chrome")
	} else if _, err := off.ReadPDF(context.Background(), nil); !errors.Is(err, ErrNoPDFReader) {
		t.Errorf("err = %v", err)
	}
}
