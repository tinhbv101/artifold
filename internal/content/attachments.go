package content

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"log"
	"mime"
	"net/http"
	"os"
	"strconv"
	"strings"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/pages"
	"teampages/internal/runtimes"
)

// AttachmentStore is satisfied by *pages.Service.
type AttachmentStore interface {
	OpenAttachment(ctx context.Context, v pages.AttachmentViewer, pageID string, id int64) (pages.Attachment, *os.File, error)
	AttachmentComments(ctx context.Context, userID int64, pageID string, attID int64) ([]pages.AttachmentComment, error)
	AddAttachmentComment(ctx context.Context, userID int64, pageID string, attID int64, in pages.AttachmentCommentIn) (pages.AttachmentComment, error)
	DeleteAttachmentComment(ctx context.Context, userID int64, pageID string, attID, id int64) error
}

// Option configures NewHandler.
type Option func(*options)

type options struct {
	att       AttachmentStore
	formFiles FormFileStore
	userLang  func(ctx context.Context, userID int64) (string, error)
	userTheme func(ctx context.Context, userID int64) (string, error)
	seeds     map[string]string
	late      func(ctx context.Context, tok Token) bool
}

// WithUserLang looks up a member's interface language, so runtime shells load the matching catalog.
func WithUserLang(f func(ctx context.Context, userID int64) (string, error)) Option {
	return func(o *options) { o.userLang = f }
}

// WithUserTheme looks up a member's colour theme, so runtime stylesheets match the shell around them.
func WithUserTheme(f func(ctx context.Context, userID int64) (string, error)) Option {
	return func(o *options) { o.userTheme = f }
}

// WithAttachments serves /t/{token}/_att/{id}[/raw|/view|/comments] from store.
func WithAttachments(store AttachmentStore) Option { return func(o *options) { o.att = store } }

const maxAttachmentCommentBody = 16 << 10

var viewerTypes = map[string]bool{"application/pdf": true, "image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}

var viewerShell = template.Must(template.New("").Parse(`<!doctype html>
<html lang="vi"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.Name}}</title>{{if .EN}}<script src="_rt/i18n.en@1.js"></script>{{end}}<link rel="stylesheet" href="_rt/attach-viewer@1.css"></head>
<body data-type="{{.Type}}" data-name="{{.Name}}" data-comments="{{if .Comments}}1{{else}}0{{end}}">
<script src="_rt/theme-swap@1.js"></script><script src="_rt/attach-viewer@1.js"></script></body></html>
`))

const viewerPolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src 'self' blob: data:; " +
	"font-src 'self' data:; worker-src 'self' blob:; base-uri 'none'; form-action 'none'"

// attachmentAccess is what the request's token allows: one attachment for a member, or any for a public reader.
type attachmentAccess struct {
	pageID           string
	attID, userID    int64
	public, comments bool
	lang, theme      string
}

func serveAttachmentRoute(w http.ResponseWriter, r *http.Request, store AttachmentStore, acc attachmentAccess, rest string) {
	idPart, sub, _ := strings.Cut(rest, "/")
	id, err := strconv.ParseInt(idPart, 10, 64)
	if err != nil || id < 1 || (!acc.public && id != acc.attID) {
		attachmentError(w, r, pages.ErrForbidden)
		return
	}
	if rt, isRuntime := strings.CutPrefix(sub, "_rt/"); isRuntime {
		runtimes.Serve(w, r, rt, cmp.Or(r.URL.Query().Get("theme"), acc.theme))
		return
	}
	if sub == "comments" || strings.HasPrefix(sub, "comments/") {
		serveAttachmentComments(w, r, store, acc, id, strings.TrimPrefix(strings.TrimPrefix(sub, "comments"), "/"))
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if sub != "" && sub != "raw" && sub != "view" {
		http.NotFound(w, r)
		return
	}
	a, f, err := store.OpenAttachment(r.Context(), pages.AttachmentViewer{UserID: acc.userID, Public: acc.public}, acc.pageID, id)
	if err != nil {
		attachmentError(w, r, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Cache-Control", cacheFor(acc.public, "private, max-age=300"))
	if sub == "view" {
		if !viewerTypes[a.ContentType] {
			http.NotFound(w, r)
			return
		}
		h.Set("Content-Type", "text/html; charset=utf-8")
		h.Set("Content-Security-Policy", h.Get("Content-Security-Policy")+"; "+viewerPolicy)
		if err := viewerShell.Execute(w, map[string]any{"Name": a.Name, "Type": a.ContentType, "Comments": acc.comments, "EN": acc.lang == i18n.EN}); err != nil {
			log.Printf("attachment viewer: %v", err)
		}
		return
	}
	ct := a.ContentType
	if strings.HasPrefix(ct, "text/") {
		ct += "; charset=utf-8"
	}
	h.Set("Content-Type", ct)
	if sub != "raw" || !viewerTypes[a.ContentType] {
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": a.Name}))
	}
	http.ServeContent(w, r, "", a.CreatedAt, f)
}

type commentJSON struct {
	ID        int64     `json:"id"`
	Parent    int64     `json:"parent,omitempty"`
	Author    string    `json:"author"`
	Page      int       `json:"page"`
	X         float64   `json:"x"`
	Y         float64   `json:"y"`
	W         float64   `json:"w"`
	H         float64   `json:"h"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"created_at"`
	Mine      bool      `json:"mine"`
	CanDelete bool      `json:"can_delete"`
}

func toCommentJSON(c pages.AttachmentComment) commentJSON {
	return commentJSON{ID: c.ID, Parent: c.ParentID, Author: c.Author, Page: c.PageNo, X: c.X, Y: c.Y, W: c.W, H: c.H,
		Body: c.Body, CreatedAt: c.CreatedAt, Mine: c.Mine, CanDelete: c.CanDelete}
}

// serveAttachmentComments answers members only; authorship always comes from the token, never the body.
func serveAttachmentComments(w http.ResponseWriter, r *http.Request, store AttachmentStore, acc attachmentAccess, attID int64, rest string) {
	if !acc.comments {
		writeJSONError(w, http.StatusForbidden, "comments are not available through a public link")
		return
	}
	ctx := r.Context()
	switch {
	case rest == "" && r.Method == http.MethodGet:
		list, err := store.AttachmentComments(ctx, acc.userID, acc.pageID, attID)
		if err != nil {
			attachmentError(w, r, err)
			return
		}
		out := make([]commentJSON, len(list))
		for i, c := range list {
			out[i] = toCommentJSON(c)
		}
		writeAttachmentJSON(w, http.StatusOK, map[string]any{"comments": out})
	case rest == "" && r.Method == http.MethodPost:
		var raw struct {
			Parent int64   `json:"parent"`
			Page   int     `json:"page"`
			X      float64 `json:"x"`
			Y      float64 `json:"y"`
			W      float64 `json:"w"`
			H      float64 `json:"h"`
			Body   string  `json:"body"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, maxAttachmentCommentBody)).Decode(&raw); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid JSON body")
			return
		}
		c, err := store.AddAttachmentComment(ctx, acc.userID, acc.pageID, attID, pages.AttachmentCommentIn{ParentID: raw.Parent, PageNo: raw.Page,
			X: raw.X, Y: raw.Y, W: raw.W, H: raw.H, Body: raw.Body})
		if err != nil {
			attachmentError(w, r, err)
			return
		}
		writeAttachmentJSON(w, http.StatusCreated, toCommentJSON(c))
	case strings.HasSuffix(rest, "/delete") && r.Method == http.MethodPost:
		cid, err := strconv.ParseInt(strings.TrimSuffix(rest, "/delete"), 10, 64)
		if err != nil {
			attachmentError(w, r, pages.ErrNotFound)
			return
		}
		if err := store.DeleteAttachmentComment(ctx, acc.userID, acc.pageID, attID, cid); err != nil {
			attachmentError(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	default:
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func writeAttachmentJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("attachment json: %v", err)
	}
}

func attachmentError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, pages.ErrNotFound):
		writeJSONError(w, http.StatusNotFound, "not found")
	case errors.Is(err, pages.ErrForbidden):
		writeJSONError(w, http.StatusForbidden, "forbidden")
	case errors.Is(err, pages.ErrInvalid):
		writeJSONError(w, http.StatusBadRequest, err.Error())
	default:
		log.Printf("attachment %s: %v", r.Method, err)
		writeJSONError(w, http.StatusInternalServerError, "internal error")
	}
}
