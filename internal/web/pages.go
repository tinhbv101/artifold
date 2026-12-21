package web

import (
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
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/sheet"
	"teampages/internal/livedata"
	"teampages/internal/pages"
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
	return hex.EncodeToString(h.Sum(nil))[:12]
}()

// tmpl maps a page template to a set holding the layout and partials.
var tmpl = func() map[string]*template.Template {
	funcs := template.FuncMap{"ago": func(t time.Time) string { return ago(time.Now(), t) }, "size": size, "reviewLabel": pages.ReviewLabel,
		"bytes": pages.HumanBytes, "quotaMB": func(n int64) int64 { return n >> 20 }}
	base := template.Must(template.New("").Funcs(funcs).ParseFS(templateFS, "templates/layout.html", "templates/_page_rows.html", "templates/_organize.html"))
	out := map[string]*template.Template{}
	sets := map[string][]string{
		"login": {"login.html"}, "list": {"list.html"}, "view": {"view.html", "_review.html"}, "new": {"new.html"},
		"error": {"error.html"}, "admin": {"admin.html"}, "keys": {"keys.html", "_key_created.html"},
		"share": {"_share_dialog.html"}, "versions": {"_versions_dialog.html"},
		"public": {"public.html"}, "data-sources": {"_data_sources_dialog.html"}, "activity": {"activity.html"},
		"status": {"status.html"}, "channels": {"channels.html"}, "audit": {"audit.html"}, "stats": {"stats.html"},
		"ai": {"ai.html"}, "unsubscribe": {"unsubscribe.html"}, "groups": {"groups.html"}, "workspaces": {"workspaces.html"},
		"save-template": {"_save_template_dialog.html"}, "externals": {"externals.html"}, "storage": {"storage.html"},
	}
	for name, files := range sets {
		set := template.Must(base.Clone())
		for _, f := range files {
			template.Must(set.ParseFS(templateFS, "templates/"+f))
		}
		out[name] = set
	}
	return out
}()

type tab struct{ Key, Label string }

var tabs = []tab{{"mine", "My pages"}, {"shared", "Shared with me"}, {"team", "Team"}, {"trash", "Trash"}}

// viewData feeds every template; page-specific fields stay zero elsewhere.
type viewData struct {
	User             auth.User
	CSRF, Title, Msg string
	Status           int
	Tabs             []tab
	Tab, Query       string
	Pages            []pages.Page
	Thumbs           map[string]string // page ID -> thumbnail URL for the list preview
	Page             pages.Page
	FrameURL         string
	Version          int // previewed old version; 0 when showing the current one
	Versions         []pages.Version
	Comments         []pages.Comment
	Backlinks        []pages.Page
	RefreshMs        int64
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
	Activity                      []activityItem
	Health                        *statusView
	Audit                         *auditView
	Channels                      []channels.Channel
	Templates                     []templates.Template
	TeamTemplates                 []templates.TeamTemplate
	Organize                      *organizeView
	Review                        *pages.Review
	Reviewers                     []auth.User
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
	Used, Quota                   int64
	Retentions                    map[int64]pages.Retention
}

type pageHandlers struct{ d Deps }

type exportLink struct{ Label, URL string }

func (h pageHandlers) data(r *http.Request, title string) viewData {
	u, _ := auth.UserFrom(r.Context())
	tok, _ := auth.SessionTokenFrom(r.Context())
	c := h.d.Cfg
	return viewData{User: u, CSRF: auth.CSRFToken(c.SigningKey, tok), Title: title, AppOrigin: c.AppOrigin,
		MaxFiles: c.MaxVersionFiles, MaxFileBytes: c.MaxFileBytes, MaxVersionBytes: c.MaxVersionBytes, LiveLabels: h.d.LiveLabels,
		Unread: h.unreadFunc(r, u.ID)}
}

func render(w http.ResponseWriter, name, block string, status int, v viewData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	v.AssetVersion = assetVersion
	if err := tmpl[name].ExecuteTemplate(w, block, v); err != nil {
		log.Printf("render %s: %v", name, err)
	}
}

// fail maps service errors to statuses; fetch and htmx callers get plain text for the toast.
func (h pageHandlers) fail(w http.ResponseWriter, r *http.Request, err error) {
	status, msg := http.StatusInternalServerError, "something went wrong"
	var conflict *pages.ConflictError
	var tooBig *http.MaxBytesError
	switch {
	case errors.Is(err, pages.ErrNotFound), errors.Is(err, apikey.ErrNotFound):
		status, msg = http.StatusNotFound, "page not found"
	case errors.Is(err, pages.ErrForbidden):
		status, msg = http.StatusForbidden, "you do not have permission to do that"
	case errors.Is(err, pages.ErrInvalid), errors.Is(err, apikey.ErrBadName):
		status, msg = http.StatusBadRequest, err.Error()
	case errors.Is(err, livedata.ErrNotConnected):
		status, msg = http.StatusConflict, err.Error()
	case errors.As(err, &conflict):
		status, msg = http.StatusConflict, fmt.Sprintf("page changed, reload (current version %d)", conflict.Current)
	case errors.As(err, &tooBig):
		status, msg = http.StatusRequestEntityTooLarge, fmt.Sprintf("upload too large (max %d MB)", h.d.Cfg.MaxVersionBytes>>20)
	default:
		log.Printf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	if r.Header.Get("HX-Request") == "true" || r.Header.Get("X-Requested-With") == "fetch" {
		http.Error(w, msg, status)
		return
	}
	v := h.data(r, "Error")
	v.Status, v.Msg = status, msg
	render(w, "error", "layout", status, v)
}

func (h pageHandlers) list(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "Pages")
	f, err := pages.ParseFilter(r.URL.Query())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Tabs = tabs
	if v.User.External {
		f, v.Tabs = pages.ListFilter{Tab: pages.TabShared, Query: f.Query}, tabs[1:2]
	}
	v.Tab, v.Query = string(f.Tab), f.Query
	list, err := h.d.Pages.List(r.Context(), v.User, f)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") != "true" && !v.User.External {
		if v.Organize, err = h.listFacets(r, v.User, f); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	v.Pages = list
	if h.d.Import != nil {
		v.ImportMax = h.d.Import.MaxUpload()
	}
	v.RefreshMs = refreshMs(h.d.Cfg.ContentTokenTTL)
	v.Thumbs = make(map[string]string, len(list))
	for _, p := range list {
		if p.DeletedAt == nil && h.d.Thumbs != nil && h.d.Thumbs.Rev(p.ID, p.CurrentVersion, p.LiveKind != "") != 0 {
			v.Thumbs[p.ID] = h.signURL(p.ID, p.CurrentVersion, v.User.ID, false, "_thumb.jpg")
		}
	}
	w.Header().Set("Vary", "HX-Request")
	// Thumbnail URLs carry short-lived tokens; never serve them from cache or bfcache.
	w.Header().Set("Cache-Control", "no-store")
	if r.Header.Get("HX-Request") == "true" {
		render(w, "list", "rows", http.StatusOK, v)
		return
	}
	render(w, "list", "layout", http.StatusOK, v)
}

func (h pageHandlers) newPage(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "New page")
	v.Templates = templates.List()
	if h.d.TeamTemplates != nil {
		var err error
		if v.TeamTemplates, err = h.d.TeamTemplates.List(r.Context(), v.User); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	render(w, "new", "layout", http.StatusOK, v)
}

// refreshMs is when pages re-fetch content URLs: a minute before the token expires.
func refreshMs(ttl time.Duration) int64 {
	return max(ttl-time.Minute, time.Minute/2).Milliseconds()
}

// frameURL signs a short-lived member token for one version of a page, bound to the viewer.
func (h pageHandlers) frameURL(id string, version int, uid int64) string {
	return h.signURL(id, version, uid, false, "index.html")
}

func (h pageHandlers) signURL(id string, version int, uid int64, public bool, path string) string {
	tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: id, Version: version,
		Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL), Public: public, UserID: uid})
	return content.URL(h.d.Cfg.ContentOrigin, tok, path)
}

func (h pageHandlers) view(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	p, version, err := h.pageAt(r, v.User)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Title, v.Page, v.FrameURL = p.Title, p, h.frameURL(p.ID, version, v.User.ID)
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
	if !v.User.External {
		if v.Organize, err = h.pageFacets(r, v.User, p); err != nil {
			h.fail(w, r, err)
			return
		}
		if err = h.loadReview(r, &v); err != nil {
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
	// A trashed page takes no writes but the owner's restore from trash.
	v.CanEdit, v.IsOwner = p.MyRole >= pages.RoleEdit && p.DeletedAt == nil, p.MyRole == pages.RoleOwner
	v.CanInvite = v.CanEdit && !v.User.External
	v.RefreshMs = refreshMs(h.d.Cfg.ContentTokenTTL)
	if p.LiveKind != "" && h.d.Hub != nil {
		v.Online = h.d.Hub.Online(p.ID)
	}
	// Old versions and trashed live pages keep the normal layout so their banners stay reachable.
	v.Live = p.LiveKind != "" && p.DeletedAt == nil && v.Version == 0
	v.TrustedRuntime = v.Live && h.d.Pages.TrustedRuntime(p)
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
			http.Error(w, "Không xuất được từ trang khác", http.StatusForbidden)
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
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
	case errors.Is(err, sheet.ErrHeavy):
		http.Error(w, err.Error(), http.StatusUnprocessableEntity)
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
		h.embedFrameURL(w, r, p, u.ID)
		return
	}
	writeFrameURL(w, h.frameURL(p.ID, version, u.ID))
}

func writeFrameURL(w http.ResponseWriter, url string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(map[string]string{"url": url}); err != nil {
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
	return "/a/" + id, h.d.Pages.Restore(r.Context(), u, id)
}

// loginPage is public, so it gets no user or CSRF token.
func loginPage(logins []*auth.Flow) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		v := viewData{Title: "Sign in", Logins: logins}
		if next := auth.SafeNext(r.URL.Query().Get("next")); next != "/" {
			v.Next = next
		}
		render(w, "login", "layout", http.StatusOK, v)
	}
}
