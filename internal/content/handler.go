package content

import (
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"teampages/internal/pages"
)

// NewHandler serves GET /t/{token}/{path...} from the version directory the token names.
// Routing is done by hand rather than ServeMux so traversal paths are never cleaned into a redirect.
func NewHandler(key []byte, fileOnDisk func(id string, v int, p string) string, now func() time.Time) http.Handler {
	// No frame-ancestors: sandboxed pages have opaque origins, which no source matches, so it would block nested iframes.
	// Clickjacking gains nothing here: the content host has no cookies and every URL carries a short-lived token.
	csp := "sandbox allow-scripts allow-forms allow-popups allow-modals allow-downloads"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		// Opaque-origin pages send Origin: null for module scripts, fonts and fetch; no credentials are ever allowed.
		h.Set("Access-Control-Allow-Origin", "*")

		rest, ok := strings.CutPrefix(r.URL.EscapedPath(), "/t/")
		if !ok {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rawTok, rawPath, ok := strings.Cut(rest, "/")
		tok, err := Verify(key, rawTok, now())
		if err != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		p, err := url.PathUnescape(rawPath)
		if !ok || err != nil {
			http.NotFound(w, r)
			return
		}
		if p == "" {
			p = "index.html"
		}
		f, fi, ok := openInVersion(fileOnDisk, tok, p)
		if !ok {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		ctype := mime.TypeByExtension(path.Ext(p))
		if ctype == "" {
			ctype = "application/octet-stream"
		}
		h.Set("Content-Type", ctype)
		h.Set("Cache-Control", "private, max-age=900") // matches the token TTL
		http.ServeContent(w, r, "", fi.ModTime(), f)
	})
}

// openInVersion opens p only if it is a valid page path naming a regular file inside the version dir.
// os.Root also refuses symlinks that point outside the version dir.
func openInVersion(fileOnDisk func(string, int, string) string, tok Token, p string) (*os.File, os.FileInfo, bool) {
	if pages.ValidatePath(p) != nil {
		return nil, nil, false
	}
	root, err := os.OpenRoot(fileOnDisk(tok.PageID, tok.Version, ""))
	if err != nil {
		return nil, nil, false
	}
	defer root.Close()
	f, err := root.Open(filepath.FromSlash(p))
	if err != nil {
		return nil, nil, false
	}
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		f.Close()
		return nil, nil, false
	}
	return f, fi, true
}
