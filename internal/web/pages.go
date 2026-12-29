package web

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/channels"
	"teampages/internal/content"
	"teampages/internal/export"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/livedata"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/templates"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static/*
var staticFS embed.FS

func staticFiles() fs.FS {
	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	return sub
}

// assetVersion busts the immutable cache on /static/ whenever an embedded file changes.
var assetVersion = func() string {
	h := sha256.New()
	err := fs.WalkDir(staticFiles(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(staticFiles(), p)
		h.Write([]byte(p))
		h.Write(b)
		return err
	})
	if err != nil {
		panic(err)
	}
	h.Write(i18n.Script(i18n.EN))
	return hex.EncodeToString(h.Sum(nil))[:12]
}()

// tmpl maps a language, then a page template, to a set holding the layout and partials; "t" is bound to that language.
var tmpl = func() map[string]map[string]*template.Template {
	out := map[string]map[string]*template.Template{}
	for _, lang := range i18n.Langs {
		out[lang] = pageSets(lang)
	}
	return out
}()

func pageSets(lang string) map[string]*template.Template {
	funcs := template.FuncMap{"ago": func(t time.Time) string { return ago(lang, time.Now(), t) }, "when": func(t time.Time) string { return t.Format(whenLayouts[lang]) }, "day": func(t time.Time) string { return t.Format(dayLayouts[lang]) }, "size": pages.HumanBytes, "took": func(d time.Duration) string { return max(d.Round(time.Second), time.Second).String() }, "reviewLabel": func(s string) string { return i18n.Phrase(lang, pages.ReviewLabel(s)) },
		"bytes": pages.HumanBytes, "quotaMB": func(n int64) int64 { return n >> 20 },
		"t": i18n.Func(lang), "tv": func(vi string, args ...any) string { return i18n.Phrase(lang, vi, args...) },
		"tm":      func(text string) string { return i18n.LocalizeText(text, lang) },
		"tvJoin":  func(vi []string) string { return i18n.PhraseList(lang, vi) },
		"helpRef": helpRefFunc(lang), "inc": func(i int) int { return i + 1 },
		"hours": hoursText(lang), "personText": personText(lang), "shortDate": dateText(lang, shortDayLayouts), "longDate": dateText(lang, dayLayouts), "clockTime": clockText(lang),
		"lang": func() string { return lang }}
	base := template.Must(template.New("").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/_page_rows.html", "templates/_bulk.html", "templates/_organize.html", "templates/_help.html", "templates/_icons.html", "templates/_tree.html"))
	out := map[string]*template.Template{}
	sets := map[string][]string{
		"login": {"login.html"}, "list": {"list.html", "_space.html"}, "view": {"view.html", "_review.html", "_reads.html", "_freshness.html", "_lock.html", "_newer.html", "_reminders.html", "_path_bar.html"}, "paths": {"paths.html", "_path_bar.html"}, "reads": {"_reads.html"},
		"freshness": {"_freshness.html"}, "broken-links": {"broken_links.html"}, "new": {"new.html"},
		"error": {"error.html"}, "tree": {"_tree.html"}, "admin": {"admin.html", "_passkey_dates.html"}, "keys": {"keys.html", "_key_created.html", "_space.html"},
		"share": {"_share_dialog.html", "_access_requests.html"}, "versions": {"_versions_dialog.html"},
		"public": {"public.html", "_newer.html"}, "data-sources": {"_data_sources_dialog.html"}, "activity": {"activity.html", "_access_requests.html", "_reads.html"}, "threads": {"threads.html"},
		"status": {"status.html"}, "channels": {"channels.html"}, "audit": {"audit.html"}, "stats": {"stats.html"},
		"ai": {"ai.html"}, "unsubscribe": {"unsubscribe.html"}, "groups": {"groups.html"}, "workspaces": {"workspaces.html"},
		"save-template": {"_save_template_dialog.html"}, "copy": {"_copy_dialog.html"}, "externals": {"externals.html"}, "storage": {"storage.html", "_space.html"}, "help": {"help.html"},
		"passkeys": {"passkeys.html", "_passkey_dates.html"}, "offline": {"offline.html"},
		"devices": {"devices.html"}, "workload": {"workload.html"}, "handover": {"handover.html"},
		"my-work": {"my-work.html", "_agenda.html", "_reminders.html"}, "calendar": {"calendar.html", "_agenda.html"},
		"glossary": {"glossary.html"}, "event": {"event.html"}, "timechoice": {"timechoice.html"}, "dailyreport": {"dailyreport.html"}, "timeoff": {"timeoff.html"}, "goals": {"goals.html"}, "decisions": {"decisions.html"},
		"hours": {"hours.html", "_hours.html"}, "board-hours": {"board_hours.html", "_hours.html"}, "hours-card": {"_hours_dialog.html", "_hours.html"},
	}
	for name, files := range sets {
		set := template.Must(base.Clone())
		for _, f := range files {
			template.Must(set.ParseFS(templateFS, "templates/"+f))
		}
		out[name] = set
	}
	return out
}

// langSets holds one parsed template set per language.
type langSets map[string]*template.Template

func perLang(build func(lang string) *template.Template) langSets {
	out := langSets{}
	for _, lang := range i18n.Langs {
		out[lang] = build(lang)
	}
	return out
}

func (s langSets) For(lang string) *template.Template { return s[i18n.Normalize(lang)] }

type tab struct{ Key, Label string }

var tabs = []tab{{"mine", "list.tab_mine"}, {"shared", "list.tab_shared"}, {"team", "list.tab_team"}, {"trash", "list.tab_trash"}}

// viewData feeds every template; page-specific fields stay zero elsewhere.
type viewData struct {
	Worker           *workerView
	Offline          *offlineView
	User             auth.User
	Lang             string
	CSRF, Title, Msg string
	CopyOnce         string
	Nav, Path        string
	Status           int
	Tabs             []tab
	Tab, Query       string
	Pages            []pages.Page
	Matches          []matchView
	ListURL          string
	FirstURL         string
	NextURL          string
	PartOnly         bool
	Thumbs           map[string]string // page ID -> thumbnail URL for the list preview
	Page             pages.Page
	FrameURL         string
	Version          int // previewed old version; 0 when showing the current one
	Versions         []pages.Version
	OldVersions      int
	OldBytes         int64
	Comments         []pages.Comment
	Backlinks        []pages.Page
	RefreshMs        int64
	ShownVersion     int
	CanEdit, IsOwner bool
	// Upload limits for the client-side pre-check.
	MaxFiles                      int
	MaxFileBytes, MaxVersionBytes int64
	AppOrigin                     string
	Shares                        []pages.Share
	PublicToken                   string
	Link                          linkView
	Emails                        []string
	Keys                          []apikey.Key
	NewKey, NewKeyName, Command   string
	Allowed                       []auth.AllowedEmail
	AdminEmail                    string
	Next, AssetVersion            string
	Notion                        livedata.Connection
	Sources, Unreadable           []livedata.Source
	Online                        []live.Author
	Live                          bool // full-screen live frame on phones
	TrustedRuntime                bool
	ExportURL                     string // .xlsx download for sheet pages
	ExportCSV                     string
	Exports                       []exportLink
	ExportPNG                     string // design artboard PNG base URL, set only when the frame may request it
	LiveLabels                    map[string]string
	Unread                        func() int // header badge; call only when rendering the header
	Approvals                     func() int // requests waiting for the user; call only when rendering
	AnswersBlocked                bool       // the form's own script keeps approval steps from taking answers
	QuizBlocked                   bool
	FormFiles                     bool // the page menu links to the files sent with the answers
	BackupAlert                   func() []string
	Activity                      []activityItem
	Snoozed                       []activityItem
	Threads                       []threadItem
	Watch                         string
	Tour                          *tourView
	Crumbs                        []pages.Crumb
	Audience                      *audienceView
	AskAccess                     *askAccessView
	AccessRequests                []pages.AccessRequest
	Tree                          []*treeItem
	MoveOptions, Siblings         []moveOption
	ParentID                      string
	Health                        *statusView
	Audit                         *auditView
	Channels                      []channels.Channel
	Templates                     []templateGroup
	Shelf                         []pages.Page
	Narrowed                      bool
	TeamTemplates                 []templates.TeamTemplate
	Organize                      *organizeView
	Review                        *pages.Review
	Reviewers                     []auth.User
	Reads                         *pages.ReadState
	ReadReport                    *pages.ReadReport
	Readers                       []pages.Reader
	ToRead                        []pages.ReadRound
	Today                         string
	Freshness                     *pages.Freshness
	Months                        []int
	BrokenLinks                   *pages.BrokenLinks
	Stats                         *statsView
	AI                            *aiView
	Digest                        *digestView
	ImportMax                     int64 // largest import upload; 0 when import is off
	Groups                        []pages.Group
	GroupShares                   []pages.GroupShare
	Workspaces                    []pages.Workspace
	WorkspaceName                 string
	Guests                        []pages.GuestInvite
	GuestRoles                    []string
	GuestDates                    [2]string
	CanInvite                     bool
	Logins                        []*auth.Flow
	Usages                        []pages.UserUsage
	TrashDays, TrashDefault       int
	Space                         pages.Storage
	DefaultQuota                  int64
	Retentions                    map[int64]pages.Retention
	PasskeysOn, RecentSignIn      bool
	Passkeys                      []auth.Passkey
	MemberPasskeys                map[string][]passkeyRow
	Devices                       []deviceRow
	Workload                      *workloadView
	Work                          *workView
	Calendar                      *calendarView
	Glossary                      *glossaryView
	Event                         *eventView
	Times                         *timesView
	Reports                       *reportView
	GlossaryURL                   string
	TimeOff                       *timeOffView
	Goals                         *goalView
	Decisions                     *decisionView
	DecisionsURL                  string
	Paths                         *pathsView
	PathBar                       *paths.Bar
	AwayURL                       string
	Hours                         *hourView
	LogsHours                     bool
	WorkspaceTerms                map[int64]int
	Handover                      *handoverView
	MobileChallenge               string // code_challenge of the app this sign-in is for
}

type pageHandlers struct{ d Deps }

type exportLink struct{ Label, URL string }

func (h pageHandlers) data(r *http.Request, title string) viewData {
	u, _ := auth.UserFrom(r.Context())
	tok, _ := auth.SessionTokenFrom(r.Context())
	c := h.d.Cfg
	lang := i18n.ForRequest(r, u.Lang)
	return viewData{Worker: h.workerFor(u), User: u, Lang: lang, CSRF: auth.CSRFToken(c.SigningKey, tok), Title: i18n.T(lang, title), Nav: title, Path: r.URL.Path, AppOrigin: c.AppOrigin,
		MaxFiles: c.MaxVersionFiles, MaxFileBytes: c.MaxFileBytes, MaxVersionBytes: c.MaxVersionBytes, LiveLabels: phraseMap(lang, h.d.LiveLabels),
		Unread: h.unreadFunc(r, u.ID), Approvals: h.waitingFunc(r, u), BackupAlert: h.backupAlertFunc(u), PasskeysOn: h.d.Passkeys != nil}
}

func render(w http.ResponseWriter, name, block string, status int, v viewData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if v.User.ID == 0 {
		w.Header().Add("Vary", "Accept-Language")
	}
	w.WriteHeader(status)
	v.AssetVersion = assetVersion
	if err := tmpl[i18n.Normalize(v.Lang)][name].ExecuteTemplate(w, block, v); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

// fail maps service errors to statuses; fetch and htmx callers get plain text for the toast.
func (h pageHandlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	lang := reqLang(r)
	var tooBig *http.MaxBytesError
	if grows := (*pages.AudienceError)(nil); errors.As(err, &grows) {
		h.askAudience(w, r, grows)
		return
	}
	if exposed := (*dashboard.PublicDataError)(nil); errors.As(err, &exposed) {
		h.askExposed(w, r, exposed)
		return
	}
	status, msg := refusal(lang, err)
	if status == 0 && errors.As(err, &tooBig) {
		status, msg = http.StatusRequestEntityTooLarge, i18n.T(lang, "error.too_large", h.d.Cfg.MaxVersionBytes>>20)
	}
	if status == 0 {
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
		status, msg = http.StatusInternalServerError, i18n.T(lang, "error.internal")
	}
	if r.Header.Get("HX-Request") == "true" || r.Header.Get("X-Requested-With") == "fetch" {
		http.Error(w, msg, status)
		return
	}
	v := h.data(r, "title.error")
	v.Status, v.Msg = status, msg
	render(w, "error", "layout", status, v)
}

func refusal(lang string, err error) (status int, msg string) {
	var conflict *pages.ConflictError
	switch {
	case errors.Is(err, pages.ErrNotFound), errors.Is(err, apikey.ErrNotFound):
		return http.StatusNotFound, i18n.T(lang, "error.page_not_found")
	case errors.Is(err, pages.ErrForbidden):
		return http.StatusForbidden, i18n.T(lang, "error.forbidden")
	case errors.Is(err, pages.ErrInvalid), errors.Is(err, apikey.ErrBadName):
		return http.StatusBadRequest, i18n.LocalizePage(err, lang)
	case errors.Is(err, pages.ErrLocked):
		return http.StatusConflict, i18n.T(lang, "lock.refused")
	case errors.Is(err, pages.ErrTooFast), errors.Is(err, pages.ErrCopyBusy):
		return http.StatusTooManyRequests, i18n.LocalizePage(err, lang)
	case errors.Is(err, pages.ErrRequestClosed):
		return http.StatusConflict, i18n.T(lang, "access.closed")
	case errors.Is(err, pages.ErrReadReplaced):
		return http.StatusConflict, i18n.T(lang, "reads.replaced")
	case errors.Is(err, livedata.ErrNotConnected):
		return http.StatusConflict, i18n.LocalizePage(err, lang)
	case errors.As(err, &conflict):
		return http.StatusConflict, i18n.T(lang, "error.conflict", conflict.Current)
	}
	return 0, ""
}

const listPartSize = 60

func listURL(f pages.ListFilter, after string) string {
	q := f.Values()
	if after != "" {
		q.Set("after", after)
	}
	return "/?" + q.Encode()
}

func (h pageHandlers) list(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "nav.pages")
	f, err := pages.ParseFilter(r.URL.Query())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Tabs = tabs
	if v.User.External {
		f, v.Tabs = pages.ListFilter{Tab: pages.TabShared, Query: f.Query}, tabs[1:2]
	}
	v.Tab, v.Query, v.Narrowed = string(f.Tab), f.Query, f.Narrowed()
	query := r.URL.Query()
	part := pages.Part{Limit: listPartSize, After: query.Get("after")}
	v.PartOnly = r.Header.Get("HX-Target") == "rows-more"
	if shown, err := strconv.Atoi(query.Get("shown")); err == nil && !v.PartOnly {
		part.Limit = max(part.Limit, shown)
	}
	list, next, err := h.d.Pages.ListPart(r.Context(), v.User, f, part)
	if err == nil && len(list) == 0 && part.After != "" && !v.PartOnly {
		part.After = ""
		list, next, err = h.d.Pages.ListPart(r.Context(), v.User, f, part)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.ListURL = listURL(f, part.After)
	if part.After != "" {
		v.FirstURL = listURL(f, "")
	}
	if next != "" {
		v.NextURL = listURL(f, next)
	}
	if r.Header.Get("HX-Request") != "true" && !v.User.External {
		if v.Organize, err = h.listFacets(r, v.User, f); err != nil {
			h.fail(w, r, err)
			return
		}
		if v.Groups, err = h.d.Pages.Groups(r.Context()); err != nil {
			h.fail(w, r, err)
			return
		}
		if v.Space, err = h.d.Pages.Storage(r.Context(), v.User.ID); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	v.Pages = list
	if part.After == "" {
		if v.Matches, err = h.matches(r, v.User, f, listMatches); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if h.d.Import != nil {
		v.ImportMax = h.d.Import.MaxUpload()
	}
	v.RefreshMs = refreshMs(h.d.Cfg.ContentTokenTTL)
	v.Thumbs = make(map[string]string, len(list))
	for _, p := range list {
		if p.DeletedAt == nil && h.d.Thumbs != nil && h.d.Thumbs.Rev(p.ID, p.CurrentVersion, p.LiveKind != "") != 0 {
			v.Thumbs[p.ID] = h.signURL(p.ID, p.CurrentVersion, v.User, "_thumb.jpg")
		}
	}
	w.Header().Set("Vary", "HX-Request")
	// Thumbnail URLs carry short-lived tokens; never serve them from cache or bfcache.
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("HX-Request") == "true" {
		block := "rows"
		if v.PartOnly {
			block = "rows-part"
		}
		render(w, "list", block, http.StatusOK, v)
		return
	}
	if v.Shelf, err = h.shelf(r, v.User, f, list); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Tour = h.tour(r, v, "list")
	render(w, "list", "layout", http.StatusOK, v)
}

func (h pageHandlers) newPage(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "common.new_page")
	v.Templates, v.ParentID = templateGroups(), r.URL.Query().Get("parent")
	if h.d.TeamTemplates != nil {
		var err error
		if v.TeamTemplates, err = h.d.TeamTemplates.List(r.Context(), v.User); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	render(w, "new", "layout", http.StatusOK, v)
}

// frameTimes returns when the frame of an open tab needs a new address, and the version to compare with newer ones when the page
// asks before it loads again. An HTML page asks, and loads its files for content.LateFiles longer; one with live data loads again on
// its own, since that data ends with the address.
func (d Deps) frameTimes(ctx context.Context, pageID, liveKind string, version int) (ms int64, shown int) {
	if liveKind == "" {
		has, err := d.Data.HasSources(ctx, pageID)
		if err != nil {
			log.Printf("web: live data of page %s: %v", pageID, err)
		} else if !has {
			return refreshMs(d.Cfg.ContentTokenTTL + content.LateFiles), version
		}
	}
	return refreshMs(d.Cfg.ContentTokenTTL), 0
}

// refreshMs is when pages re-fetch content URLs: a minute before the token expires.
func refreshMs(ttl time.Duration) int64 {
	return max(ttl-time.Minute, time.Minute/2).Milliseconds()
}

// frameURL signs a short-lived member token for one version of a page, bound to the viewer.
func (h pageHandlers) frameURL(id string, version int, u auth.User) string {
	return h.signURL(id, version, u, "index.html")
}

func (h pageHandlers) signURL(id string, version int, u auth.User, path string) string {
	tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: id, Version: version,
		Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL), UserID: u.ID, Session: u.Session,
		Shell: path == "index.html" && h.d.Pages.ShellVersion(id, version)})
	return content.URL(h.d.Cfg.ContentOrigin, tok, path)
}

func (h pageHandlers) view(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	p, version, err := h.pageAt(r, v.User)
	if err != nil {
		h.failView(w, r, v.User, err)
		return
	}
	v.Title, v.Page, v.FrameURL = p.Title, p, h.frameURL(p.ID, version, v.User)
	h.markPageRead(r, v.User.ID, p.ID)
	h.recordView(r, p, v.User.ID)
	if ownSite(r) {
		if err := h.d.Pages.Visit(r.Context(), v.User, p.ID); err != nil {
			log.Printf("visit %s: %v", p.ID, err)
		}
	}
	if version != p.CurrentVersion {
		v.Version = version
	}
	if v.Crumbs, err = h.d.Pages.Breadcrumb(r.Context(), v.User, p.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	if !v.User.External {
		if v.Organize, err = h.pageFacets(r, v.User, p); err != nil {
			h.fail(w, r, err)
			return
		}
		if err = h.loadReview(r, &v); err != nil {
			h.fail(w, r, err)
			return
		}
		if err = h.loadReads(r, &v); err != nil {
			h.fail(w, r, err)
			return
		}
		if err = h.loadFreshness(r, &v); err != nil {
			h.fail(w, r, err)
			return
		}
		if err = h.loadPathBar(r, &v); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if v.Comments, err = h.d.Pages.ListComments(r.Context(), v.User, p.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Backlinks, err = h.d.Pages.Backlinks(r.Context(), v.User, p.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Watch, err = h.d.Notify.Watch(r.Context(), v.User.ID, p.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	// A trashed page takes no writes but the owner's restore from trash.
	v.CanEdit, v.IsOwner = p.MyRole >= pages.RoleEdit && p.DeletedAt == nil, p.MyRole == pages.RoleOwner
	v.CanInvite = v.CanEdit && !v.User.External
	v.RefreshMs = refreshMs(h.d.Cfg.ContentTokenTTL)
	if p.LiveKind == "" && p.DeletedAt == nil {
		if v.RefreshMs, v.ShownVersion = h.d.frameTimes(r.Context(), p.ID, p.LiveKind, p.CurrentVersion); v.Version != 0 {
			v.ShownVersion = 0
		}
	}
	if p.LiveKind != "" && h.d.Hub != nil {
		v.Online = h.d.Hub.Online(p.ID)
	}
	// Old versions and trashed live pages keep the normal layout so their banners stay reachable.
	v.Live = p.LiveKind != "" && p.DeletedAt == nil && v.Version == 0
	v.TrustedRuntime = v.Live && h.d.Pages.TrustedRuntime(p)
	if v.TrustedRuntime && p.LiveKind == doc.Kind.Name && h.d.Glossary != nil && !v.User.External {
		v.GlossaryURL = "/a/" + p.ID + "/glossary"
	}
	if v.TrustedRuntime && p.LiveKind == doc.Kind.Name && h.d.Decisions != nil && !v.User.External {
		v.DecisionsURL = decisionsPath + "/find?except=" + p.ID
	}
	if v.TrustedRuntime && v.CanEdit && h.showsAway(p, v.User) {
		v.AwayURL = "/a/" + p.ID + "/away"
	}
	v.LogsHours = v.TrustedRuntime && h.logsHours(p, v.User)
	if v.AnswersBlocked, err = h.answersBlocked(r, v); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.QuizBlocked, err = h.quizBlocked(r, v); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.FormFiles, err = h.hasFormFiles(r, v); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.Live && (p.LiveKind == live.Board.Name || p.LiveKind == doc.Kind.Name) {
		v.Tour = h.tour(r, v, p.LiveKind)
	}
	if p.LiveKind == sheet.Kind.Name && p.DeletedAt == nil {
		v.ExportURL = "/a/" + p.ID + "/export.xlsx"
	}
	if p.LiveKind == livedb.Kind.Name && p.DeletedAt == nil {
		v.ExportURL, v.ExportCSV = "/a/"+p.ID+"/export.xlsx", "/a/"+p.ID+"/export.csv"
	}
	// Exports render the current version, so an old version or a trashed page offers none.
	if h.d.Export.Enabled() && p.DeletedAt == nil && v.Version == 0 {
		v.Exports, v.ExportPNG = exportLinks(p)
	}
	render(w, "view", "layout", http.StatusOK, v)
}

// exportLinks lists the menu items for p; a design's PNG needs an artboard, so it comes from the frame's focus view instead.
func exportLinks(p pages.Page) (links []exportLink, designPNG string) {
	base := "/a/" + p.ID + "/export."
	for _, f := range export.Formats(p.LiveKind) {
		switch {
		case p.LiveKind == design.Kind.Name && f == "png":
			designPNG = base + f
		case p.LiveKind == design.Kind.Name:
			links = append(links, exportLink{"PDF các slide", base + f})
		default:
			links = append(links, exportLink{strings.ToUpper(f), base + f})
		}
	}
	return links, designPNG
}

// exportFile downloads the current version rendered by Chrome as format.
func (h pageHandlers) exportFile(format string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// GET routes also match HEAD (link previews), which must not spend a render.
		if r.Method == http.MethodHead {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// The Lax session cookie rides along on cross-site navigations, which could burn the export slots.
		if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			http.Error(w, i18n.Phrase(reqLang(r), "Không xuất được từ trang khác"), http.StatusForbidden)
			return
		}
		u, _ := auth.UserFrom(r.Context())
		res, err := h.d.Export.Export(r.Context(), u.ID, r.PathValue("id"), format, r.URL.Query().Get("artboard"))
		if err != nil {
			status, msg := export.Message(err)
			switch status {
			case http.StatusInternalServerError:
				log.Printf("export %s %s: %v", r.PathValue("id"), format, err)
			case http.StatusTooManyRequests, http.StatusServiceUnavailable:
				w.Header().Set("Retry-After", "10")
			}
			http.Error(w, msg, status)
			return
		}
		w.Header().Set("Content-Type", res.MIME)
		w.Header().Set("Content-Disposition", sheet.ContentDisposition(res.Filename, format))
		w.Header().Set("Content-Length", strconv.Itoa(len(res.Data)))
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(res.Data) // the client went away; nothing to report
	}
}

// export downloads a sheet page as .xlsx; a page that is not a sheet is not found.
func (h pageHandlers) export(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	err := sheet.ServeExport(w, r, h.d.Live, u.ID, r.PathValue("id"))
	var notLive *live.NotLiveError
	if errors.As(err, &notLive) && notLive.Kind == livedb.Kind.Name {
		h.serveDBExport(w, r, u, "xlsx")
		return
	}
	switch {
	case errors.Is(err, sheet.ErrBusy):
		w.Header().Set("Retry-After", "10")
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusServiceUnavailable)
	case errors.Is(err, sheet.ErrHeavy):
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusUnprocessableEntity)
	case errors.Is(err, live.ErrNotLive):
		h.fail(w, r, pages.ErrNotFound)
	case err != nil:
		h.fail(w, r, err)
	}
}

func (h pageHandlers) frameURLJSON(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	p, version, err := h.pageAt(r, u)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if r.URL.Query().Get("embed") != "" {
		h.embedFrameURL(w, r, p, u)
		return
	}
	if !ownFrame(r) {
		tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: p.ID, Version: version, Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL), UserID: u.ID, Session: u.Session})
		writeFrameURL(w, content.URL(h.d.Cfg.ContentOrigin, tok, "index.html"), version)
		return
	}
	writeFrameJSON(w, map[string]any{"url": h.frameURL(p.ID, version, u), "version": version, "shell": h.d.Pages.ShellVersion(p.ID, version)})
}

func ownFrame(r *http.Request) bool { return r.URL.Query().Get("own") == "1" }

func writeFrameURL(w http.ResponseWriter, url string, version int) {
	writeFrameJSON(w, map[string]any{"url": url, "version": version})
}

func writeFrameJSON(w http.ResponseWriter, v map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("frame-url: %v", err)
	}
}

func (h pageHandlers) create(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	fields, files, err := pages.ReadUpload(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	p, err := h.d.Pages.Create(r.Context(), u, fields["title"], files)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if err := h.placeUnder(r, u, p, fields["parent"]); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/a/"+p.ID, http.StatusSeeOther)
}

func (h pageHandlers) newVersion(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	fields, files, err := pages.ReadUpload(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	base, err := strconv.Atoi(fields["base_version"])
	if err != nil || base < 1 {
		h.fail(w, r, fmt.Errorf("%w: base_version is required", pages.ErrInvalid))
		return
	}
	id := r.PathValue("id")
	if _, err := h.d.Pages.NewVersion(r.Context(), u, id, base, files, nil); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/a/"+id, http.StatusSeeOther)
}

// action runs a form POST on one page, then redirects to the returned path.
func (h pageHandlers) action(do func(r *http.Request, u auth.User, id string) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		to, err := do(r, u, r.PathValue("id"))
		if err != nil {
			h.fail(w, r, err)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

func (h pageHandlers) rename(r *http.Request, u auth.User, id string) (string, error) {
	return "/a/" + id, h.d.Pages.Rename(r.Context(), u, id, r.PostFormValue("title"))
}

func (h pageHandlers) remove(r *http.Request, u auth.User, id string) (string, error) {
	return "/?tab=trash", h.d.Pages.Delete(r.Context(), u, id)
}

func (h pageHandlers) restore(r *http.Request, u auth.User, id string) (string, error) {
	return "/a/" + id, dashboard.Restore(r.Context(), h.d.Live, h.d.Pages, u, id, r.PostFormValue("confirm"))
}
