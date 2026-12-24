package thumbs

import (
	"context"
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"teampages/internal/runtimes"
)

const (
	pdfHost        = "pdf.invalid"
	pdfReadTimeout = 30 * time.Second
	pdfMaxPages    = 2000
	pdfMaxChars    = 1 << 20
	pdfMaxAnswer   = 8 << 20

	pdfjsFile       = "pdfjs@6.5.438.mjs"
	pdfjsWorkerFile = "pdfjs-worker@6.5.438.mjs"
	pdfPolicy       = "default-src 'none'; script-src 'self'; worker-src 'self'; connect-src 'self'; img-src 'self'"
)

var (
	// ErrPDFUnreadable means pdf.js refused the file: damaged or locked with a password.
	ErrPDFUnreadable = errors.New("pdf: unreadable")
	// ErrPDFNoAnswer means Chrome took the file and then crashed or ran out of time.
	ErrPDFNoAnswer = errors.New("pdf: no answer")
	// ErrNoPDFReader means Chrome is off.
	ErrNoPDFReader = errors.New("pdf: no reader")
)

// PDFReader reads the text of a PDF, one string per page.
type PDFReader interface {
	ReadPDF(ctx context.Context, open func() (io.ReadCloser, error)) ([]string, error)
}

var _ PDFReader = (*Chrome)(nil)

//go:embed pdfread.mjs
var pdfReadScript []byte

// ReadPDF runs the shipped pdf.js on one file inside Chrome. An error that is neither ErrPDFUnreadable nor ErrPDFNoAnswer is Chrome's, not the file's.
func (c *Chrome) ReadPDF(ctx context.Context, open func() (io.ReadCloser, error)) (pages []string, err error) {
	profile, err := c.newProfile()
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, removeProfile(profile)) }()
	desk, err := newPDFDesk(open)
	if err != nil {
		return nil, err
	}
	defer desk.close()

	rctx, cancel := context.WithTimeout(ctx, c.pdfTimeout)
	defer cancel()
	go func() {
		select {
		case <-desk.done:
			cancel()
		case <-rctx.Done():
		}
	}()
	args := append([]string{"--headless", "--dump-dom", "--js-flags=--max-old-space-size=512"}, guardArgs(desk.addr(), filepath.Join(profile, "data"))...)
	stderr, runErr, _ := runGroup(c.command(rctx, profile, append(args, desk.url())))

	answer, fetched := desk.result()
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case answer != nil && answer.Error == "":
		return answer.Pages, nil
	case answer != nil:
		return nil, fmt.Errorf("%w: %.80q", ErrPDFUnreadable, answer.Error)
	case fetched:
		return nil, fmt.Errorf("%w: %v", ErrPDFNoAnswer, runErr)
	}
	return nil, fmt.Errorf("chrome: file never asked for: %v: %s", runErr, stderr.redacted(desk.url(), desk.page))
}

type pdfAnswer struct {
	Pages []string `json:"pages"`
	Error string   `json:"error"`
}

// pdfDesk is the only server one PDF run can reach: Chrome's proxy, which hands out the reader page, pdf.js and the
// one file, each once and under a random path, takes one answer and refuses every other request.
type pdfDesk struct {
	ln   net.Listener
	srv  *http.Server
	page *url.URL
	open func() (io.ReadCloser, error)
	done chan struct{}

	mu      sync.Mutex
	served  map[string]bool
	fetched bool
	answer  *pdfAnswer
}

func newPDFDesk(open func() (io.ReadCloser, error)) (*pdfDesk, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("pdf desk: %w", err)
	}
	d := &pdfDesk{ln: ln, page: &url.URL{Scheme: "http", Host: pdfHost, Path: "/" + rand.Text() + "/"}, open: open,
		done: make(chan struct{}), served: map[string]bool{}}
	d.srv = &http.Server{Handler: d, ReadHeaderTimeout: 10 * time.Second}
	go d.srv.Serve(ln)
	return d, nil
}

func (d *pdfDesk) addr() string { return d.ln.Addr().String() }

func (d *pdfDesk) url() string { return d.page.String() }

func (d *pdfDesk) close() { d.srv.Close() }

func (d *pdfDesk) result() (answer *pdfAnswer, fetched bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.answer, d.fetched
}

var pdfDeskMethods = map[string]string{"": http.MethodGet, "read.mjs": http.MethodGet, "pdf.mjs": http.MethodGet, "worker.mjs": http.MethodGet,
	"raw": http.MethodGet, "hold": http.MethodGet, "done": http.MethodPost}

// take reports whether r is the first request for one of the run's own paths.
func (d *pdfDesk) take(r *http.Request) (name string, ok bool) {
	name, ours := strings.CutPrefix(r.URL.Path, d.page.Path)
	method, known := pdfDeskMethods[name]
	if !ours || !known || r.Method != method || r.Host != pdfHost || r.URL.Host != pdfHost || r.URL.Scheme != "http" {
		return "", false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.served[name] {
		return "", false
	}
	d.served[name] = true
	d.fetched = d.fetched || name == "raw"
	return name, true
}

func (d *pdfDesk) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	name, ok := d.take(r)
	if !ok {
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	switch name {
	case "":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", pdfPolicy)
		fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><body data-max-pages="%d" data-max-chars="%d"><img src="hold" alt=""><script type="module" src="read.mjs"></script>`,
			pdfMaxPages, pdfMaxChars)
	case "read.mjs":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(pdfReadScript)
	case "pdf.mjs":
		runtimes.Serve(w, r, pdfjsFile, "")
	case "worker.mjs":
		runtimes.Serve(w, r, pdfjsWorkerFile, "")
	case "raw":
		d.serveFile(w)
	case "hold":
		select {
		case <-d.done:
		case <-r.Context().Done():
		}
	case "done":
		d.finish(w, r)
	}
}

func (d *pdfDesk) serveFile(w http.ResponseWriter) {
	f, err := d.open()
	if err != nil {
		http.Error(w, "gone", http.StatusNotFound)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/pdf")
	io.Copy(w, f)
}

func (d *pdfDesk) finish(w http.ResponseWriter, r *http.Request) {
	var a pdfAnswer
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, pdfMaxAnswer)).Decode(&a); err != nil {
		a = pdfAnswer{Error: "answer refused"}
	}
	d.mu.Lock()
	d.answer = &a
	d.mu.Unlock()
	close(d.done)
	w.WriteHeader(http.StatusNoContent)
}
