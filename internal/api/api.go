// Package api is the JSON API for the mobile apps: Bearer session tokens only, never cookies.
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/agenda"
	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/calfeed"
	"teampages/internal/config"
	"teampages/internal/content"
	"teampages/internal/dailyreport"
	"teampages/internal/export"
	"teampages/internal/glossary"
	"teampages/internal/goals"
	"teampages/internal/importer"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/push"
	"teampages/internal/teamevents"
	"teampages/internal/timechoice"
	"teampages/internal/timelog"
	"teampages/internal/timeoff"
	"teampages/internal/webhooks"
	"teampages/internal/workload"
)

type Deps struct {
	Cfg     config.Config
	Auth    *auth.Store
	Keys    *apikey.Service
	Pages   *pages.Service
	Live    *live.Server // sheet export
	Export  *export.Service
	Notify  *notify.Store
	Devices *push.Store
	// Push lists the configured push providers ("fcm", "apns").
	Push []string
	// Thumbs gives a thumbnail's revision (file mtime), 0 when it does not exist; nil means none do.
	Thumbs interface {
		Rev(pageID string, version int, live bool) int64
	}
	// Import turns uploaded exports into pages in the background; nil turns it off.
	Import *importer.Service
	// Webhooks and Calendar serve the webhook and calendar feed settings; nil turns each off.
	Webhooks *webhooks.Service
	Calendar *calfeed.Service
	// Automations serves the rule editor's API; nil turns it off.
	Automations *automations.Service
	// Forms serves the approval requests of forms; nil turns them off.
	Forms *form.Service
	// Workload adds up estimated hours per person and week; nil turns it off.
	Workload *workload.Service
	// Agenda lists what waits for the caller; nil turns it off.
	Agenda *agenda.Service
	// Glossary keeps the terms explained in documents; nil turns it off.
	Glossary *glossary.Service
	// Events keeps the events of the team; nil turns them off.
	Events *teamevents.Service
	// Times asks which of several times suits people; nil turns it off.
	Times *timechoice.Service
	// Reports asks people a few questions on chosen days; nil turns it off.
	Reports *dailyreport.Service
	// TimeOff keeps the days people are away; nil turns it off.
	TimeOff *timeoff.Service
	// Hours keeps the time people write down for cards; nil turns it off.
	Hours *timelog.Service
	// Goals keeps the goals of each quarter; nil turns them off.
	Goals *goals.Service
	// Decisions lists the decisions of documents; nil turns it off.
	Decisions *doc.DecisionIndex
	// Paths keeps the reading paths; nil turns them off.
	Paths *paths.Service
}

type api struct{ d Deps }

// handler returns the status and the value to encode; a nil body writes no content.
type handler func(r *http.Request, u auth.User) (int, any, error)

// Same cap as web form posts; uploads get the version limit plus multipart overhead.
const jsonBodyLimit = 64 << 10

func New(d Deps) http.Handler {
	a := api{d}
	authed := func(limit int64, h handler) http.Handler {
		return a.bearer(limitBody(limit, a.run(h)))
	}
	j := func(h handler) http.Handler { return authed(jsonBodyLimit, h) }
	upload := func(h handler) http.Handler { return authed(d.Cfg.MaxVersionBytes+1<<20, h) }

	mux := http.NewServeMux()
	mux.Handle("/api/v1/", a.run(func(*http.Request, auth.User) (int, any, error) { return 0, nil, pages.ErrNotFound }))
	mux.HandleFunc("GET /api/v1/openapi.json", serveSpec)
	mux.Handle("POST /api/v1/auth/token", limitBody(jsonBodyLimit, a.run(a.token)))
	mux.Handle("DELETE /api/v1/auth/session", j(a.logout))
	mux.Handle("GET /api/v1/me", j(a.me))
	mux.Handle("GET /api/v1/pages", j(a.listPages))
	mux.Handle("POST /api/v1/pages", upload(a.createPage))
	mux.Handle("GET /api/v1/templates", j(a.listTemplates))
	mux.Handle("GET /api/v1/pages/recent", j(a.recentPages))
	mux.Handle("PUT /api/v1/pages/{id}/tags", j(a.setTags))
	mux.Handle("PUT /api/v1/pages/{id}/folder", j(a.moveToFolder))
	mux.Handle("GET /api/v1/tags", j(a.listTags))
	mux.Handle("GET /api/v1/owners", j(a.listOwners))
	mux.Handle("GET /api/v1/folders", j(a.listFolders))
	mux.Handle("POST /api/v1/folders", j(a.createFolder))
	mux.Handle("PATCH /api/v1/folders/{fid}", j(a.renameFolder))
	mux.Handle("DELETE /api/v1/folders/{fid}", j(a.deleteFolder))
	mux.Handle("GET /api/v1/views", j(a.listViews))
	mux.Handle("POST /api/v1/views", j(a.saveView))
	mux.Handle("DELETE /api/v1/views/{vid}", j(a.deleteView))
	mux.Handle("GET /api/v1/pages/{id}", j(a.getPage))
	mux.Handle("PATCH /api/v1/pages/{id}", j(a.renamePage))
	mux.Handle("DELETE /api/v1/pages/{id}", j(a.trashPage))
	mux.Handle("POST /api/v1/pages/{id}/restore", j(a.restorePage))
	mux.Handle("GET /api/v1/pages/{id}/frame-url", j(a.frameURLHandler))
	mux.Handle("GET /api/v1/pages/{id}/export.xlsx", a.bearer(http.HandlerFunc(a.export)))
	mux.Handle("GET /api/v1/pages/{id}/export.pdf", a.bearer(a.exportFile("pdf")))
	mux.Handle("GET /api/v1/pages/{id}/export.png", a.bearer(a.exportFile("png")))
	mux.Handle("POST /api/v1/pages/{id}/versions", upload(a.newVersion))
	mux.Handle("GET /api/v1/pages/{id}/versions", j(a.listVersions))
	mux.Handle("POST /api/v1/pages/{id}/versions/{v}/restore", j(a.restoreVersion))
	mux.Handle("GET /api/v1/pages/{id}/history", j(a.liveHistory))
	mux.Handle("POST /api/v1/pages/{id}/history/{sid}/restore", j(a.liveRestore))
	mux.Handle("GET /api/v1/pages/{id}/diff", j(a.pageDiff))
	mux.Handle("PUT /api/v1/pages/{id}/pin", j(a.pin(true)))
	mux.Handle("DELETE /api/v1/pages/{id}/pin", j(a.pin(false)))
	mux.Handle("GET /api/v1/pages/{id}/comments", j(a.listComments))
	mux.Handle("POST /api/v1/pages/{id}/comments", j(a.addComment))
	mux.Handle("DELETE /api/v1/pages/{id}/comments/{cid}", j(a.deleteComment))
	mux.Handle("GET /api/v1/pages/{id}/sharing", j(a.sharing))
	mux.Handle("PUT /api/v1/pages/{id}/shares", j(a.setShare))
	mux.Handle("DELETE /api/v1/pages/{id}/shares/{email}", j(a.removeShare))
	mux.Handle("PUT /api/v1/pages/{id}/team-access", j(a.teamAccess))
	mux.Handle("PUT /api/v1/pages/{id}/group-shares", j(a.setGroupShare))
	mux.Handle("PUT /api/v1/pages/{id}/workspace", j(a.moveWorkspace))
	mux.Handle("PUT /api/v1/pages/{id}/parent", j(a.setParent))
	mux.Handle("PUT /api/v1/pages/{id}/inherit", j(a.setInherit))
	mux.Handle("GET /api/v1/pages/{id}/breadcrumb", j(a.breadcrumb))
	mux.Handle("GET /api/v1/tree", j(a.pageTree))
	mux.Handle("GET /api/v1/groups", j(a.listGroups))
	mux.Handle("GET /api/v1/workspaces", j(a.listWorkspaces))
	mux.Handle("PUT /api/v1/pages/{id}/public-link", j(a.enablePublicLink))
	mux.Handle("DELETE /api/v1/pages/{id}/public-link", j(a.disablePublicLink))
	mux.Handle("GET /api/v1/pages/{id}/public-link", j(a.publicLinkOptions))
	mux.Handle("PATCH /api/v1/pages/{id}/public-link", j(a.patchPublicLink))
	mux.Handle("GET /api/v1/pages/{id}/people", j(a.people))
	mux.Handle("GET /api/v1/pages/{id}/review", j(a.reviewStatus))
	mux.Handle("POST /api/v1/pages/{id}/review", j(a.requestReview))
	mux.Handle("POST /api/v1/pages/{id}/review/decide", j(a.decideReview))
	mux.Handle("GET /api/v1/notifications", j(a.listNotifications))
	mux.Handle("POST /api/v1/notifications/read", j(a.readNotifications))
	mux.Handle("POST /api/v1/notifications/snooze", j(a.snoozeNotification))
	mux.Handle("GET /api/v1/pages/{id}/watch", j(a.getWatch))
	mux.Handle("PUT /api/v1/pages/{id}/watch", j(a.setWatch))
	mux.Handle("GET /api/v1/my-threads", j(a.myThreads))
	mux.Handle("POST /api/v1/push/devices", j(a.registerDevice))
	mux.Handle("DELETE /api/v1/push/devices", j(a.unregisterDevice))
	mux.Handle("GET /api/v1/emails", j(a.emails))
	mux.Handle("GET /api/v1/keys", j(a.listKeys))
	mux.Handle("POST /api/v1/keys", j(a.createKey))
	mux.Handle("DELETE /api/v1/keys/{id}", j(a.revokeKey))
	mux.Handle("GET /api/v1/admin/whitelist", j(adminOnly(a.whitelist)))
	mux.Handle("POST /api/v1/admin/whitelist", j(adminOnly(a.addAllowed)))
	mux.Handle("DELETE /api/v1/admin/whitelist/{email}", j(adminOnly(a.removeAllowed)))
	a.sessionRoutes(mux, j)
	a.accessRoutes(mux, j)
	a.readRoutes(mux, j)
	a.siteRoutes(mux, j)
	if d.Webhooks != nil {
		a.webhookRoutes(mux, j)
	}
	if d.Calendar != nil {
		a.calendarRoutes(mux, j)
	}
	if d.Automations != nil {
		a.automationRoutes(mux, j)
	}
	if d.Forms != nil {
		a.approvalRoutes(mux, j)
		a.quizRoutes(mux, j)
	}
	if d.Workload != nil {
		a.workloadRoutes(mux, j)
	}
	if d.Agenda != nil {
		mux.Handle("GET /api/v1/my-work", j(a.myWork))
	}
	if d.Glossary != nil {
		a.glossaryRoutes(mux, j)
	}
	if d.Events != nil {
		a.eventRoutes(mux, j)
	}
	if d.Times != nil {
		a.timeChoiceRoutes(mux, j)
	}
	if d.Reports != nil {
		a.dailyReportRoutes(mux, j)
	}
	if d.TimeOff != nil {
		a.timeOffRoutes(mux, j)
	}
	if d.Hours != nil {
		a.timeLogRoutes(mux, j)
	}
	if d.Goals != nil {
		a.goalRoutes(mux, j)
	}
	if d.Paths != nil {
		a.pathRoutes(mux, j)
	}
	if d.Decisions != nil {
		mux.Handle("GET /api/v1/decisions", j(a.decisions))
	}
	a.clipRoutes(mux)
	a.attachmentRoutes(mux, authed, j)
	a.quickActionRoutes(mux, j)
	a.lockRoutes(mux, j)
	mux.Handle("POST /api/v1/pages/{id}/copy", j(a.copyPage))
	a.reminderRoutes(mux, j)
	if d.Import != nil {
		mux.Handle("POST /api/v1/import", authed(d.Import.MaxUpload()+1<<20, a.startImport))
		mux.Handle("GET /api/v1/import", j(a.importStatus))
		mux.Handle("DELETE /api/v1/import", j(a.cancelImport))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Responses carry tokens, keys and signed URLs.
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

func limitBody(n int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, n)
		next.ServeHTTP(w, r)
	})
}

// bearer reads only the Authorization header, so a browser's cookies can never act here (no CSRF).
func (a api) bearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if len(h) < 7 || !strings.EqualFold(h[:7], "bearer ") || strings.TrimSpace(h[7:]) == "" {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		tok := strings.TrimSpace(h[7:])
		if strings.HasPrefix(tok, keyTokenPrefix) && a.keyAuth(w, r, tok, next) {
			return
		}
		u, err := a.d.Auth.SessionUser(r.Context(), tok)
		if errors.Is(err, auth.ErrNoSession) || (err == nil && u.External) {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if err != nil {
			log.Printf("api session lookup: %v", err)
			writeError(w, http.StatusInternalServerError, "internal error")
			return
		}
		next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), u, tok)))
	})
}

func adminOnly(h handler) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		if !u.IsAdmin {
			return 0, nil, pages.ErrNotFound // same as the web: admin routes stay hidden
		}
		return h(r, u)
	}
}

func (a api) run(h handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		status, body, err := h(r, u)
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if body == nil {
			w.WriteHeader(status)
			return
		}
		if m, ok := body.(map[string]string); ok && m["error"] != "" {
			m["error"] = i18n.LocalizeText(m["error"], reqLang(r))
		}
		writeJSON(w, status, body)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("api encode: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// fail mirrors the web's error mapping; a conflict also reports the current version.
func (a api) fail(w http.ResponseWriter, r *http.Request, err error) {
	var conflict *pages.ConflictError
	var tooBig *http.MaxBytesError
	var grows *pages.AudienceError
	var exposed *dashboard.PublicDataError
	var ask *goals.AskError
	switch {
	case errors.As(err, &ask):
		writeJSON(w, http.StatusConflict, map[string]string{"error": ask.Text(reqLang(r)), "confirm": ask.Hash})
	case errors.As(err, &exposed):
		lang := reqLang(r)
		msg := i18n.T(lang, "share-dialog.public_data_unconfirmed_0", exposed.Sources(lang))
		if exposed.Restore {
			msg = exposed.RestoreText(lang)
		}
		if g := exposed.Audience; g != nil {
			msg += " " + i18n.T(lang, "tree.gives_0_people_1_pages", g.Users, g.Pages)
		}
		writeJSON(w, http.StatusConflict, map[string]string{"error": msg, "confirm": exposed.Hash})
	case errors.As(err, &grows):
		writeJSON(w, http.StatusConflict, map[string]any{"error": i18n.Localize(grows, reqLang(r)), "added_users": grows.Users, "added_pages": grows.Pages, "confirm": grows.Hash})
	case errors.Is(err, auth.ErrInvalidCode):
		writeError(w, http.StatusBadRequest, i18n.Localize(err, reqLang(r)))
	case errors.Is(err, pages.ErrNotFound), errors.Is(err, apikey.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, pages.ErrLocked):
		writeError(w, http.StatusConflict, i18n.T(reqLang(r), "lock.refused"))
	case errors.Is(err, pages.ErrTooFast), errors.Is(err, pages.ErrCopyBusy):
		writeError(w, http.StatusTooManyRequests, i18n.Localize(err, reqLang(r)))
	case errors.Is(err, pages.ErrRequestClosed):
		writeError(w, http.StatusConflict, i18n.T(reqLang(r), "access.closed"))
	case errors.Is(err, pages.ErrReadReplaced):
		writeError(w, http.StatusConflict, i18n.T(reqLang(r), "reads.replaced"))
	case errors.Is(err, pages.ErrForbidden):
		writeError(w, http.StatusForbidden, "you do not have permission to do that")
	case errors.Is(err, pages.ErrInvalid), errors.Is(err, apikey.ErrBadName):
		writeError(w, http.StatusBadRequest, i18n.Localize(err, reqLang(r)))
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": fmt.Sprintf("page changed, reload (current version %d)", conflict.Current), "current_version": conflict.Current})
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("request too large (max %d bytes)", tooBig.Limit))
	default:
		log.Printf("api %s: %v", r.Pattern, err) // pattern, not path: paths can hold emails
		writeError(w, http.StatusInternalServerError, "something went wrong")
	}
}

// readJSON decodes the request body into v; a body that is too large keeps its MaxBytesError.
func readJSON(r *http.Request, v any) error {
	err := json.NewDecoder(r.Body).Decode(v)
	var tooBig *http.MaxBytesError
	if err == nil || errors.As(err, &tooBig) {
		return err
	}
	return fmt.Errorf("%w: invalid JSON body", pages.ErrInvalid)
}

func ts(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func optTS(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := ts(*t)
	return &s
}

// frameURL signs a short-lived content URL for one version of a page, bound to the caller.
func (a api) frameURL(r *http.Request, id string, version int) string {
	return a.contentURL(r, id, version, "index.html")
}

func (a api) contentURL(r *http.Request, id string, version int, path string) string {
	u, _ := auth.UserFrom(r.Context())
	sess, _ := auth.SessionTokenFrom(r.Context())
	tok := content.Sign(a.d.Cfg.SigningKey, content.Token{PageID: id, Version: version, Exp: time.Now().Add(a.d.Cfg.ContentTokenTTL), UserID: u.ID, Session: u.Session,
		View: sess == "", Shell: path == "index.html" && a.d.Pages.ShellVersion(id, version)})
	return content.URL(a.d.Cfg.ContentOrigin, tok, path)
}

// refreshMs is when clients re-fetch content URLs: a minute before the token expires, as on the web.
func (a api) refreshMs() int64 {
	return max(a.d.Cfg.ContentTokenTTL-time.Minute, time.Minute/2).Milliseconds()
}

func reqLang(r *http.Request) string {
	u, _ := auth.UserFrom(r.Context())
	return i18n.ForRequest(r, u.Lang)
}
