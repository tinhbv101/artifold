// Package web routes requests by host: the app UI on the app origin, untrusted pages on the content origin.
package web

import (
	"log"
	"net/http"
	"net/url"
	"strings"

	"teampages/internal/apikey"
	"teampages/internal/archive"
	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/channels"
	"teampages/internal/config"
	"teampages/internal/export"
	"teampages/internal/live"
	"teampages/internal/livedata"
	"teampages/internal/monitor"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

type Deps struct {
	Cfg     config.Config
	Auth    *auth.Store
	Google  *auth.Google
	Keys    *apikey.Service
	Pages   *pages.Service
	MCP     http.Handler
	API     http.Handler // JSON API for the mobile apps, mounted at /api/v1/
	Content http.Handler
	Data    *livedata.Service
	Hub     *live.Hub    // who is online on a live page
	Live    *live.Server // sheet export
	Export  *export.Service
	Notify  *notify.Store
	// LiveLabels maps a live kind to its badge text.
	LiveLabels map[string]string
	// Thumbs gives a thumbnail's revision (file mtime), 0 when it does not exist; nil means none do.
	Thumbs interface {
		Rev(pageID string, version int, live bool) int64
	}
	// Monitor answers /healthz on every host, records 5xx answers and feeds /admin/status; nil turns all three off.
	Monitor   *monitor.Monitor
	Channels  *channels.Service
	Audit     *audit.Log
	ZipExport *archive.Exporter
}

func hostOf(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return ""
	}
	return u.Host
}

func NewServer(deps Deps) http.Handler {
	appHost, contentHost := hostOf(deps.Cfg.AppOrigin), hostOf(deps.Cfg.ContentOrigin)
	app := appMux(deps)
	csp := "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: https://*.googleusercontent.com " +
		deps.Cfg.ContentOrigin + "; frame-src " + deps.Cfg.ContentOrigin + " blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self' https://accounts.google.com"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if deps.Monitor != nil {
			if r.URL.Path == "/healthz" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
				deps.Monitor.ServeHTTP(w, r)
				return
			}
			w = recordErrors(w, r, deps.Monitor)
		}
		switch {
		case strings.EqualFold(r.Host, contentHost):
			// No mux in front: it would redirect raw ../ paths before the handler's own checks.
			deps.Content.ServeHTTP(w, r)
		case strings.EqualFold(r.Host, appHost):
			w.Header().Set("Content-Security-Policy", csp)
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			app.ServeHTTP(w, r)
		default:
			http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
		}
	})
}

// Small cap for form posts; uploads get the version limit plus multipart overhead.
const formBodyLimit = 64 << 10

func limitBody(n int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, n)
		next.ServeHTTP(w, r)
	})
}

func appMux(deps Deps) http.Handler {
	key := deps.Cfg.SigningKey
	signedIn := auth.RequireUser(deps.Auth)
	csrf := auth.CheckWrite(key, deps.Cfg.AppOrigin)
	// The body cap runs before CheckWrite, which may parse a form.
	writeN := func(n int64, h http.HandlerFunc) http.Handler { return signedIn(limitBody(n, csrf(h))) }
	write := func(h http.HandlerFunc) http.Handler { return writeN(formBodyLimit, h) }
	upload := func(h http.HandlerFunc) http.Handler { return writeN(deps.Cfg.MaxVersionBytes+1<<20, h) }
	read := func(h http.HandlerFunc) http.Handler { return signedIn(h) }
	ph := pageHandlers{deps}

	mux := http.NewServeMux()
	static := http.StripPrefix("/static/", http.FileServerFS(staticFiles()))
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") { // no directory listings
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		static.ServeHTTP(w, r)
	})
	mux.HandleFunc("GET /login", loginPage)
	mux.HandleFunc("GET /auth/google", deps.Google.Start)
	mux.HandleFunc("GET /auth/mobile/start", deps.Google.MobileStart)
	mux.HandleFunc("GET /auth/callback", deps.Google.Callback)
	mux.Handle("POST /logout", write(func(w http.ResponseWriter, r *http.Request) {
		tok, _ := auth.SessionTokenFrom(r.Context())
		if err := deps.Auth.DeleteSession(r.Context(), tok); err != nil {
			log.Printf("logout: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		auth.ClearSessionCookie(w)
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	}))
	mux.Handle("GET /{$}", read(ph.list))
	mux.Handle("GET /new", read(ph.newPage))
	mux.Handle("GET /quick", read(ph.quick))
	mux.Handle("POST /a/{id}/tags", write(ph.action(ph.setTags)))
	mux.Handle("POST /a/{id}/folder", write(ph.action(ph.moveToFolder)))
	mux.Handle("POST /folders", write(ph.userAction(ph.createFolder)))
	mux.Handle("POST /folders/{fid}/delete", write(ph.userAction(ph.deleteFolder)))
	mux.Handle("POST /folders/{fid}/rename", write(ph.userAction(ph.renameFolder)))
	mux.Handle("POST /views", write(ph.userAction(ph.saveView)))
	mux.Handle("POST /views/{vid}/delete", write(ph.userAction(ph.deleteView)))
	mux.Handle("POST /pages", upload(ph.create))
	mux.Handle("POST /pages/template", write(ph.createFromTemplate))
	mux.Handle("GET /a/{id}", read(ph.view))
	mux.Handle("GET /a/{id}/frame-url", read(ph.frameURLJSON))
	mux.Handle("GET /a/{id}/export.xlsx", read(ph.export))
	mux.Handle("GET /a/{id}/export.pdf", read(ph.exportFile("pdf")))
	mux.Handle("GET /a/{id}/export.png", read(ph.exportFile("png")))
	mux.Handle("POST /a/{id}/versions", upload(ph.newVersion))
	mux.Handle("GET /a/{id}/versions", read(ph.versionsDialog))
	mux.Handle("POST /a/{id}/versions/{v}/restore", write(ph.action(ph.restoreVersion)))
	mux.Handle("GET /a/{id}/history", read(ph.historyDialog))
	mux.Handle("GET /a/{id}/history/{sid}/preview", read(ph.historyPreview))
	mux.Handle("POST /a/{id}/history/{sid}/restore", write(ph.restoreSnapshot))
	mux.Handle("POST /a/{id}/rename", write(ph.action(ph.rename)))
	mux.Handle("POST /a/{id}/delete", write(ph.action(ph.remove)))
	mux.Handle("POST /a/{id}/restore", write(ph.action(ph.restore)))
	mux.Handle("POST /a/{id}/pin", write(ph.pin))
	mux.Handle("POST /a/{id}/comments", write(ph.commentAction(ph.addComment)))
	mux.Handle("POST /a/{id}/comments/{cid}/delete", write(ph.commentAction(ph.deleteComment)))
	mux.Handle("GET /a/{id}/share", read(ph.shareDialog))
	mux.Handle("POST /a/{id}/shares", write(ph.shareAction(ph.addShare)))
	mux.Handle("POST /a/{id}/shares/delete", write(ph.shareAction(ph.removeShare)))
	mux.Handle("POST /a/{id}/team-access", write(ph.shareAction(ph.teamAccess)))
	mux.Handle("POST /a/{id}/public", write(ph.shareAction(ph.setPublicLink)))
	mux.Handle("GET /a/{id}/data-sources", read(ph.dataSourcesDialog))
	mux.Handle("POST /a/{id}/data-sources", write(ph.dataSourceAction(ph.addDataSource)))
	mux.Handle("POST /a/{id}/data-sources/delete", write(ph.dataSourceAction(ph.removeDataSource)))
	lh := newLinkHandlers(ph)
	mux.HandleFunc("GET /p/{token}", lh.publicView)
	mux.HandleFunc("GET /p/{token}/frame-url", lh.publicFrameURLJSON)
	mux.Handle("POST /p/{token}/unlock", limitBody(formBodyLimit, http.HandlerFunc(lh.unlock)))
	mux.Handle("POST /p/{token}/comments", limitBody(formBodyLimit, http.HandlerFunc(lh.guestComment)))
	mux.Handle("POST /a/{id}/public/options", write(ph.shareAction(ph.setLinkOptions)))
	mux.Handle("POST /a/{id}/guest-comments/{cid}/hide", write(ph.commentAction(ph.hideGuestComment)))
	mux.Handle("POST /a/{id}/guest-comments/{cid}/delete", write(ph.commentAction(ph.deleteGuestComment)))
	mux.Handle("GET /a/{id}/people", read(ph.people))
	mux.Handle("GET /activity", read(ph.activity))
	mux.Handle("POST /activity/read", write(ph.readAll))
	mux.Handle("GET /emails", read(ph.emails))
	mux.Handle("GET /keys", read(ph.keys))
	mux.Handle("POST /keys", write(ph.createKey))
	mux.Handle("POST /keys/{id}/revoke", write(ph.revokeKey))
	mux.Handle("POST /settings/notion", write(ph.connectNotion))
	mux.Handle("POST /settings/notion/delete", write(ph.disconnectNotion))
	mux.Handle("GET /admin/whitelist", read(ph.adminOnly(ph.whitelist)))
	mux.Handle("POST /admin/whitelist", write(ph.adminOnly(ph.addAllowed)))
	mux.Handle("POST /admin/whitelist/delete", write(ph.adminOnly(ph.removeAllowed)))
	if deps.Monitor != nil {
		mux.Handle("GET /admin/status", read(ph.adminOnly(ph.status)))
	}
	if deps.Audit != nil {
		mux.Handle("GET /admin/audit", read(ph.adminOnly(ph.adminAudit)))
		mux.Handle("GET /a/{id}/audit", read(ph.pageAudit))
	}
	if deps.ZipExport != nil {
		mux.Handle("POST /export/pages.zip", write(ph.exportAll))
	}
	if deps.Channels != nil {
		mux.Handle("GET /admin/channels", read(ph.adminOnly(ph.channels)))
		mux.Handle("POST /admin/channels", write(ph.adminOnly(ph.addChannel)))
		mux.Handle("POST /admin/channels/{cid}/delete", write(ph.adminOnly(ph.deleteChannel)))
		mux.Handle("POST /admin/channels/{cid}/test", write(ph.adminOnly(ph.testChannel)))
	}
	if deps.API != nil {
		mux.Handle("/api/v1/", deps.API)
	}
	if deps.MCP != nil {
		mux.Handle("/mcp", deps.MCP)
	}
	return mux
}
