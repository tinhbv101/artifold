package content

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"teampages/internal/i18n"
	"teampages/internal/pages"
	"teampages/internal/runtimes"
)

// DataServer answers /t/{token}/_data/{name} for a member token.
type DataServer interface {
	ServeData(w http.ResponseWriter, r *http.Request, pageID, name string)
}

// LiveServer answers /t/{token}/_live/{rest}; it verifies the token and method itself.
type LiveServer interface {
	ServeLive(w http.ResponseWriter, r *http.Request, rawTok, rest string)
}

// NewHandler serves GET /t/{token}/{path...} from the version directory the token names.
// Routing is done by hand rather than ServeMux so traversal paths are never cleaned into a redirect.
// thumbPath locates the stored thumbnail for /t/{token}/_thumb.jpg, and whether it is replaced in place; nil or "" means none.
// publicGen reports whether a public token's generation still grants the page (its public link or a published site);
// a public token it refuses gets 403. nil skips the check.
func NewHandler(key []byte, fileOnDisk func(id string, v int, p string) string, thumbPath func(pageID string, version int) (string, bool), data DataServer, live LiveServer, publicGen func(ctx context.Context, pageID string, gen int64) error, now func() time.Time, opts ...Option) http.Handler {
	var o options
	for _, opt := range opts {
		opt(&o)
	}
	// No frame-ancestors: sandboxed pages have opaque origins, which no source matches, so it would block nested iframes.
	// Clickjacking gains nothing here: the content host has no cookies and every URL carries a short-lived token.
	csp := "sandbox allow-scripts allow-forms allow-popups allow-popups-to-escape-sandbox allow-modals allow-downloads"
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
		rawTok, rawPath, ok := strings.Cut(rest, "/")
		rawTok, pathTheme := cutTheme(rawTok)
		askedTheme := cmp.Or(r.URL.Query().Get("theme"), pathTheme)
		// Before the method check: live routes take POST and accept live tokens, which Verify rejects.
		if liveRest, isLive := strings.CutPrefix(rawPath, "_live/"); ok && isLive {
			if live == nil {
				writeJSONError(w, http.StatusNotFound, "not found")
			} else {
				live.ServeLive(w, r, rawTok, liveRest)
			}
			return
		}
		if attRest, isAtt := strings.CutPrefix(rawPath, "_att/"); ok && isAtt && o.att != nil {
			if at, err := VerifyAttachment(key, rawTok, now()); err == nil {
				serveAttachmentRoute(w, r, o.att, attachmentAccess{pageID: at.PageID, attID: at.AttID, userID: at.UserID, comments: at.Comments, lang: o.viewerLang(r, Token{UserID: at.UserID}), theme: o.viewerTheme(r, Token{UserID: at.UserID}, "")}, attRest)
				return
			}
			tok, err := Verify(key, rawTok, now())
			if err != nil || !tok.Public || (publicGen != nil && publicGen(r.Context(), tok.PageID, tok.LinkGen) != nil) {
				writeJSONError(w, http.StatusForbidden, "forbidden")
				return
			}
			serveAttachmentRoute(w, r, o.att, attachmentAccess{pageID: tok.PageID, public: true, lang: o.viewerLang(r, Token{})}, attRest)
			return
		}
		if id, isFormFile := strings.CutPrefix(rawPath, "_ff/"); ok && isFormFile && o.formFiles != nil {
			serveFormFile(w, r, o.formFiles, key, rawTok, id, now())
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			h.Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		p, perr := url.PathUnescape(rawPath)
		name, isData := strings.CutPrefix(p, "_data/")
		tok, err := o.verifyFile(r, key, rawTok, isData, now())
		if err == nil && tok.Public && publicGen != nil && publicGen(r.Context(), tok.PageID, tok.LinkGen) != nil {
			err = ErrBadToken
		}
		if err != nil {
			if isData {
				writeJSONError(w, http.StatusForbidden, "forbidden")
			} else {
				http.Error(w, "forbidden", http.StatusForbidden)
			}
			return
		}
		if !ok || perr != nil {
			http.NotFound(w, r)
			return
		}
		// Checked before file serving so no page file can shadow the data, runtime or thumbnail routes.
		if p == "_thumb.jpg" {
			serveThumb(w, r, thumbPath, tok)
			return
		}
		if isData {
			serveData(w, r, data, tok, name)
			return
		}
		if rt, isRuntime := strings.CutPrefix(p, "_rt/"); isRuntime {
			runtimes.Serve(w, r, rt, o.viewerTheme(r, tok, askedTheme))
			return
		}
		if o.hidesSeed(fileOnDisk, tok, p) {
			http.NotFound(w, r)
			return
		}
		serveFile(w, r, fileOnDisk, tok, p, o.viewerLang(r, tok))
	})
}

func cacheFor(public bool, member string) string {
	if public {
		return "private, no-cache"
	}
	return member
}

func serveFile(w http.ResponseWriter, r *http.Request, fileOnDisk func(string, int, string) string, tok Token, p, lang string) {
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
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Cache-Control", cacheFor(tok.Public, "private, max-age=900"))
	if tok.UserID == 0 {
		w.Header().Set("Vary", "Accept-Language")
	}
	var body io.ReadSeeker = f
	size := fi.Size()
	if lang == i18n.EN && strings.HasPrefix(ctype, "text/html") {
		if b, ok := withRuntimeCatalog(f, size); ok {
			body, size = bytes.NewReader(b), int64(len(b))
		} else if _, err := f.Seek(0, io.SeekStart); err != nil {
			http.Error(w, "read failed", http.StatusInternalServerError)
			return
		}
	}
	if strings.HasPrefix(ctype, "text/html") && !tok.Shell && !tok.Render {
		var err error
		if body, err = withLinkScript(body, size); err != nil {
			http.Error(w, "read failed", http.StatusInternalServerError)
			return
		}
	}
	http.ServeContent(w, r, "", fi.ModTime(), body)
}

func serveThumb(w http.ResponseWriter, r *http.Request, thumbPath func(string, int) (string, bool), tok Token) {
	var fp string
	var mutable bool
	if thumbPath != nil {
		fp, mutable = thumbPath(tok.PageID, tok.Version)
	}
	if fp == "" {
		http.NotFound(w, r)
		return
	}
	f, err := os.Open(fp)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	// A version's thumbnail never changes, so it may outlive the token; a live one is rewritten in place.
	if mutable || tok.Public {
		w.Header().Set("Cache-Control", "private, no-cache")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=86400")
	}
	http.ServeContent(w, r, "", fi.ModTime(), f)
}

var dataName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,39}$`)

func serveData(w http.ResponseWriter, r *http.Request, data DataServer, tok Token, name string) {
	switch {
	case data == nil || !dataName.MatchString(name):
		writeJSONError(w, http.StatusNotFound, "not found")
	case tok.Public:
		writeJSONError(w, http.StatusForbidden, "data is not available through a public link")
	case tok.Render:
		writeJSONError(w, http.StatusForbidden, "forbidden")
	default:
		data.ServeData(w, r, tok.PageID, name)
	}
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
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
