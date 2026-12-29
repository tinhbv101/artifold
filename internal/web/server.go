// Package web routes requests by host: the app UI on the app origin, untrusted pages on the content origin.
package web

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"strings"

	"teampages/internal/agenda"
	"teampages/internal/ai"
	"teampages/internal/apikey"
	"teampages/internal/archive"
	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/calfeed"
	"teampages/internal/channels"
	"teampages/internal/config"
	"teampages/internal/dailyreport"
	"teampages/internal/digest"
	"teampages/internal/export"
	"teampages/internal/forges"
	"teampages/internal/glossary"
	"teampages/internal/goals"
	"teampages/internal/importer"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/livedata"
	"teampages/internal/monitor"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/pageviews"
	"teampages/internal/paths"
	"teampages/internal/semantic"
	"teampages/internal/teamevents"
	"teampages/internal/templates"
	"teampages/internal/timechoice"
	"teampages/internal/timelog"
	"teampages/internal/timeoff"
	"teampages/internal/webhooks"
	"teampages/internal/workload"
)

type Deps struct {
	Cfg     config.Config
	Auth    *auth.Store
	Google  *auth.Google
	Logins  []*auth.Flow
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
	Backups   *archive.Checker
	Channels  *channels.Service
	Audit     *audit.Log
	ZipExport *archive.Exporter
	// Views records page views and feeds the owner's stats page; nil turns both off.
	Views *pageviews.Recorder
	// AI runs the assistant with each member's own provider key; nil turns it off.
	AI *ai.Service
	// Semantic keeps each member's opt-in meaning-based index; nil (or AI nil) turns search by meaning and "Hỏi" off.
	Semantic *semantic.Service
	// Import turns uploaded exports into pages in the background; nil turns it off.
	Import *importer.Service
	// SiteText gives a site page's public text for site search; nil searches plain pages' files and live pages' titles.
	SiteText pages.SiteText
	// Digest keeps each member's email digest setting and serves unsubscribe links; nil turns both off.
	Digest *digest.Service
	// Webhooks serves the webhook settings and /hooks/in; Calendar the ICS feed. nil turns each off.
	Webhooks *webhooks.Service
	Calendar *calfeed.Service
	// TeamTemplates keeps pages saved as team templates; nil turns "Lưu làm mẫu" and the team gallery off.
	TeamTemplates *templates.Team
	// Automations serves the "Tự động hoá" editor; nil turns it off.
	Automations *automations.Service
	// Forges serves GitHub/GitLab token settings and /hooks/forge; nil turns both off.
	Forges *forges.Service
	// Passkeys signs members in without an identity provider; nil turns it off.
	Passkeys *auth.Passkeys
	// Forms serves the approval steps of forms and their requests; nil turns both off.
	Forms *form.Service
	// Workload adds up estimated hours per person and week; nil turns the screen off.
	Workload *workload.Service
	// Agenda gathers what waits for a person and what has a day, for "Việc của tôi" and "Lịch".
	Agenda *agenda.Service
	// Glossary keeps the terms explained in documents; nil turns it off.
	Glossary *glossary.Service
	// Events keeps the events of the team; nil turns them off.
	Events *teamevents.Service
	// Times asks which of several times suits people; nil turns it off. It needs Events.
	Times *timechoice.Service
	// Reports asks people a few questions on chosen days; nil turns it off. It needs Events and Glossary.
	Reports *dailyreport.Service
	// TimeOff keeps the days people are away; nil turns it off.
	TimeOff *timeoff.Service
	// Hours keeps the time people write down for cards; nil turns it off.
	Hours *timelog.Service
	// Goals keeps the goals of each quarter; nil turns them off.
	Goals *goals.Service
	// Decisions lists the decisions of documents; nil turns it off.
	Decisions *doc.DecisionIndex
	// Paths keeps the reading paths; nil turns them off. It needs Events and Glossary.
	Paths *paths.Service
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
	pinned, err := deps.Pages.MapSiteHosts(context.Background(), deps.Cfg.SiteHosts)
	if err != nil {
		log.Printf("TP_SITE_HOSTS: %v; custom hosts serve nothing", err)
	}
	app := appMux(deps)
	siteHosts := map[string]http.Handler{}
	for host := range deps.Cfg.SiteHosts {
		if pinned[host] == 0 {
			log.Printf("TP_SITE_HOSTS: %s maps to no site; it serves nothing and its slug stays reserved until fixed", host)
		}
		siteHosts[host] = newSiteHandlers(pageHandlers{deps}).hostMux(pinned[host])
	}
	csp := "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data: https://*.googleusercontent.com " +
		deps.Cfg.ContentOrigin + "; frame-src " + deps.Cfg.ContentOrigin + " blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self' https://accounts.google.com artifold:"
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
		case siteHosts[strings.ToLower(r.Host)] != nil:
			w.Header().Set("Content-Security-Policy", csp)
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			siteHosts[strings.ToLower(r.Host)].ServeHTTP(w, r)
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
	signedIn := func(h http.Handler) http.Handler { return auth.RequireUser(deps.Auth)(guestGate(h)) }
	csrf := auth.CheckWrite(key, deps.Cfg.AppOrigin)
	// The body cap runs before CheckWrite, which may parse a form.
	writeN := func(n int64, h http.HandlerFunc) http.Handler { return signedIn(limitBody(n, csrf(h))) }
	write := func(h http.HandlerFunc) http.Handler { return writeN(formBodyLimit, h) }
	upload := func(h http.HandlerFunc) http.Handler { return writeN(deps.Cfg.MaxVersionBytes+1<<20, h) }
	read := func(h http.HandlerFunc) http.Handler { return signedIn(h) }
	ph := pageHandlers{deps}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /static/", staticHandler())
	mux.HandleFunc("GET /i18n/en.js", scriptCatalog)
	mux.HandleFunc("GET /login", ph.login)
	if deps.Passkeys != nil {
		passkeyHandlers{ph}.routes(mux, read, write)
	}
	mux.HandleFunc("GET /docs/api", ph.apiDocs)
	mux.HandleFunc("GET /auth/google", deps.Google.Start)
	mux.HandleFunc("GET /auth/mobile/start", ph.mobileLogin(mobileStart(deps.Google.Flow, deps.Logins)))
	mux.HandleFunc("POST /auth/mobile/confirm", auth.MobileConfirm(deps.Auth))
	for _, f := range deps.Logins {
		mux.HandleFunc("GET /auth/"+f.Name, f.Start)
		mux.HandleFunc("GET /auth/"+f.Name+"/callback", f.Callback)
	}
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
	mux.Handle("GET /a/{id}/save-template", read(ph.saveTemplateDialog))
	mux.Handle("POST /a/{id}/save-template", write(ph.saveTemplate))
	mux.Handle("POST /templates/{tid}/delete", write(ph.deleteTeamTemplate))
	mux.Handle("GET /a/{id}", read(ph.view))
	mux.Handle("GET /a/{id}/frame-url", read(ph.frameURLJSON))
	mux.Handle("GET /a/{id}/export.xlsx", read(ph.export))
	mux.Handle("GET /a/{id}/export.csv", read(ph.exportDB("csv")))
	mux.Handle("GET /a/{id}/export.pdf", read(ph.exportFile("pdf")))
	mux.Handle("GET /a/{id}/export.png", read(ph.exportFile("png")))
	mux.Handle("POST /a/{id}/versions", upload(ph.newVersion))
	mux.Handle("GET /a/{id}/versions", read(ph.versionsDialog))
	mux.Handle("POST /a/{id}/versions/{v}/restore", write(ph.action(ph.restoreVersion)))
	mux.Handle("POST /a/{id}/versions/{v}/delete", write(ph.deleteVersion))
	mux.Handle("POST /a/{id}/versions/delete-old", write(ph.deleteVersion))
	mux.Handle("GET /a/{id}/history", read(ph.historyDialog))
	mux.Handle("GET /a/{id}/history/{sid}/preview", read(ph.historyPreview))
	mux.Handle("POST /a/{id}/history/{sid}/restore", write(ph.restoreSnapshot))
	mux.Handle("GET /a/{id}/diff", read(ph.pageDiff))
	mux.Handle("GET /a/{id}/diff/visual", read(ph.diffVisual))
	mux.Handle("POST /a/{id}/rename", write(ph.action(ph.rename)))
	mux.Handle("POST /a/{id}/delete", write(ph.action(ph.remove)))
	mux.Handle("POST /a/{id}/restore", write(ph.action(ph.restore)))
	mux.Handle("POST /a/{id}/pin", write(ph.pin))
	mux.Handle("POST /a/{id}/comments", write(ph.postComment))
	mux.Handle("POST /a/{id}/comments/{cid}/delete", write(ph.commentAction(ph.deleteComment)))
	mux.Handle("POST /a/{id}/comments/{cid}/react", write(ph.commentAction(ph.reactComment)))
	mux.Handle("GET /a/{id}/share", read(ph.shareDialog))
	mux.Handle("POST /a/{id}/shares", write(ph.shareAction(ph.addShare)))
	mux.Handle("POST /a/{id}/shares/delete", write(ph.shareAction(ph.removeShare)))
	mux.Handle("POST /a/{id}/team-access", write(ph.shareAction(ph.teamAccess)))
	mux.Handle("POST /a/{id}/group-shares", write(ph.shareAction(ph.setGroupShare)))
	mux.Handle("POST /a/{id}/workspace", write(ph.shareAction(ph.moveWorkspace)))
	mux.Handle("POST /a/{id}/public", write(ph.shareAction(ph.setPublicLink)))
	qrHandlers{ph}.routes(mux, read)
	mux.Handle("GET /a/{id}/data-sources", read(ph.dataSourcesDialog))
	mux.Handle("POST /a/{id}/data-sources", write(ph.dataSourceAction(ph.addDataSource)))
	mux.Handle("POST /a/{id}/data-sources/delete", write(ph.dataSourceAction(ph.removeDataSource)))
	lh := newLinkHandlers(ph)
	newSiteHandlers(ph).routes(mux, read, write)
	mux.HandleFunc("GET /p/{token}", lh.publicView)
	mux.HandleFunc("GET /p/{token}/frame-url", lh.publicFrameURLJSON)
	mux.Handle("POST /p/{token}/unlock", limitBody(formBodyLimit, http.HandlerFunc(lh.unlock)))
	mux.Handle("POST /p/{token}/comments", limitBody(formBodyLimit, http.HandlerFunc(lh.guestComment)))
	mux.Handle("POST /a/{id}/public/options", write(ph.shareAction(ph.setLinkOptions)))
	mux.Handle("POST /a/{id}/guest-comments/{cid}/hide", write(ph.commentAction(ph.hideGuestComment)))
	mux.Handle("POST /a/{id}/guest-comments/{cid}/delete", write(ph.commentAction(ph.deleteGuestComment)))
	mux.Handle("GET /a/{id}/people", read(ph.people))
	mux.Handle("POST /a/{id}/review", write(ph.action(ph.requestReview)))
	mux.Handle("POST /a/{id}/review/decide", write(ph.action(ph.decideReview)))
	if deps.Views != nil {
		mux.Handle("GET /a/{id}/stats", read(ph.pageStats))
	}
	mux.Handle("GET /activity", read(ph.activity))
	mux.Handle("POST /activity/read", write(ph.readAll))
	mux.Handle("POST /activity/{nid}/snooze", write(ph.snooze))
	mux.Handle("GET /activity/threads", read(ph.myThreads))
	mux.Handle("POST /a/{id}/watch", write(ph.setWatch))
	mux.Handle("GET /emails", read(ph.emails))
	mux.Handle("GET /keys", read(ph.keys))
	mux.Handle("POST /keys", write(ph.createKey))
	mux.Handle("POST /keys/{id}/revoke", write(ph.revokeKey))
	mux.Handle("POST /settings/notion", write(ph.connectNotion))
	mux.Handle("POST /settings/notion/delete", write(ph.disconnectNotion))
	mux.Handle("GET /admin/whitelist", read(ph.adminOnly(ph.whitelist)))
	mux.Handle("POST /admin/whitelist", write(ph.adminOnly(ph.addAllowed)))
	mux.Handle("POST /admin/whitelist/delete", write(ph.adminOnly(ph.removeAllowed)))
	mux.Handle("GET /admin/groups", read(ph.adminOnly(ph.adminGroups)))
	mux.Handle("POST /admin/groups", write(ph.adminOnly(ph.userAction(ph.createGroup))))
	mux.Handle("POST /admin/groups/{gid}/delete", write(ph.adminOnly(ph.userAction(ph.deleteGroup))))
	mux.Handle("POST /admin/groups/{gid}/members", write(ph.adminOnly(ph.userAction(ph.addGroupMember))))
	mux.Handle("POST /admin/groups/{gid}/members/delete", write(ph.adminOnly(ph.userAction(ph.removeGroupMember))))
	mux.Handle("GET /admin/workspaces", read(ph.adminOnly(ph.adminWorkspaces)))
	mux.Handle("POST /admin/workspaces", write(ph.adminOnly(ph.userAction(ph.createWorkspace))))
	mux.Handle("POST /admin/workspaces/{wid}/delete", write(ph.adminOnly(ph.userAction(ph.deleteWorkspace))))
	mux.Handle("POST /admin/workspaces/{wid}/members", write(ph.adminOnly(ph.userAction(ph.addWorkspaceMember))))
	mux.Handle("POST /admin/workspaces/{wid}/members/delete", write(ph.adminOnly(ph.userAction(ph.removeWorkspaceMember))))
	if deps.Monitor != nil {
		mux.Handle("GET /admin/status", read(ph.adminOnly(ph.status)))
		mux.Handle("POST /admin/status/check-backup", write(ph.adminOnly(ph.checkBackup)))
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
	if deps.AI != nil {
		mux.Handle("GET /settings/ai", read(ph.aiSettings))
		mux.Handle("GET /settings/ai/status", read(ph.aiStatus))
		mux.Handle("POST /settings/ai", write(ph.aiAction(ph.aiSave)))
		mux.Handle("POST /settings/ai/{provider}/delete", write(ph.aiAction(ph.aiDelete)))
		mux.Handle("POST /settings/ai/{provider}/default", write(ph.aiAction(ph.aiDefault)))
		mux.Handle("POST /settings/ai/{provider}/test", write(ph.aiTest))
		mux.Handle("POST /a/{id}/ai", writeN(aiBodyLimit, ph.aiRun))
		mux.Handle("POST /a/{id}/ai/reply", writeN(aiBodyLimit, ph.aiReply))
	}
	if deps.AI != nil && deps.Semantic != nil {
		mux.Handle("POST /settings/semantic", write(ph.semAction(ph.semEnable)))
		mux.Handle("POST /settings/semantic/{action}", write(ph.semAction(ph.semControl)))
		mux.Handle("GET /settings/semantic", read(ph.semSettings))
		mux.Handle("GET /semantic/status", read(ph.semStatus))
		mux.Handle("POST /semantic/search", writeN(aiBodyLimit, ph.semSearch))
		mux.Handle("POST /semantic/ask", writeN(aiBodyLimit, ph.semAsk))
	}
	if deps.Import != nil {
		mux.Handle("POST /import", writeN(deps.Import.MaxUpload()+importOverhead, ph.importStart))
		mux.Handle("GET /import", read(ph.importStatus))
		mux.Handle("POST /import/cancel", write(ph.importCancel))
	}
	mux.Handle("POST /settings/lang", write(ph.setLang))
	mux.Handle("POST /settings/theme", write(ph.setTheme))
	if deps.Digest != nil {
		mux.Handle("POST /settings/digest", write(ph.setDigest))
		mux.HandleFunc("GET /digest/unsubscribe/{token}", ph.unsubscribe)
		mux.Handle("POST /digest/unsubscribe/{token}", limitBody(formBodyLimit, http.HandlerFunc(ph.unsubscribe)))
	}
	externalHandlers{ph}.routes(mux, read, write)
	helpHandlers{ph}.routes(mux, read, write)
	storageHandlers{ph}.routes(mux, read, write)
	handoverHandlers{ph}.routes(mux, read, write)
	deviceHandlers{ph}.routes(mux, read, write)
	accessHandlers{ph}.routes(mux, write)
	readHandlers{ph}.routes(mux, read, write)
	freshnessHandlers{ph}.routes(mux, read, write)
	lockHandlers{ph}.routes(mux, read, write)
	copyHandlers{ph}.routes(mux, read, write)
	reminderHandlers{ph}.routes(mux, write)
	bulkHandlers{ph}.routes(mux, write)
	offlineHandlers{ph}.routes(mux, read)
	treeHandlers{ph}.routes(mux, read, write)
	attachHandlers{ph}.routes(mux, read, writeN)
	if deps.Webhooks != nil {
		hookHandlers{ph}.routes(mux, read, write)
	}
	if deps.Automations != nil {
		autoHandlers{ph}.routes(mux, read, write)
	}
	if deps.Forges != nil {
		forgeHandlers{ph}.routes(mux, read, write)
	}
	if deps.Forms != nil {
		approvalHandlers{ph}.routes(mux, read, write)
		quizHandlers{ph}.routes(mux, read, write)
		formFileHandlers{ph}.routes(mux, read)
	}
	if deps.Workload != nil {
		workloadHandlers{ph}.routes(mux, read, write)
	}
	if deps.Agenda != nil {
		workHandlers{ph}.routes(mux, read, write)
		calendarHandlers{ph}.routes(mux, read)
	}
	if deps.Glossary != nil {
		glossaryHandlers{ph}.routes(mux, read, write)
	}
	if deps.Events != nil {
		eventHandlers{ph}.routes(mux, read, write)
	}
	if deps.Times != nil {
		timesHandlers{ph}.routes(mux, read, write)
	}
	if deps.Reports != nil {
		reportHandlers{ph}.routes(mux, read, writeN)
	}
	if deps.TimeOff != nil {
		timeOffHandlers{ph}.routes(mux, read, write)
	}
	if deps.Hours != nil {
		hourHandlers{ph}.routes(mux, read, write)
	}
	if deps.Goals != nil {
		goalHandlers{ph}.routes(mux, read, write)
	}
	if deps.Paths != nil {
		pathHandlers{ph}.routes(mux, read, write, writeN)
	}
	if deps.Decisions != nil {
		decisionHandlers{ph}.routes(mux, read)
	}
	if deps.API != nil {
		mux.Handle("/api/v1/", deps.API)
	}
	if deps.MCP != nil {
		mux.Handle("/mcp", deps.MCP)
	}
	return mux
}
