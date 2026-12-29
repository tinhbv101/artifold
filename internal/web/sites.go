package web

import (
	"cmp"
	"encoding/json"
	"errors"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const (
	siteSearchesPerMinute = 20
	siteFrameSuffix       = "/frame-url"
)

type accentOpt struct{ ID, Label string }

var accentLabels = map[string]string{"clay": "Đất nung", "blue": "Xanh dương", "green": "Xanh lá", "violet": "Tím", "rose": "Hồng", "slate": "Xám"}

var sitesTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["error"].Clone()).ParseFS(templateFS, "templates/sites.html", "templates/site.html", "templates/_newer.html"))
})

// sitesView feeds the owner's "Trang web" pages.
type sitesView struct {
	viewData
	Sites     []pages.Site
	Edit      *pages.Site
	MyPages   []pages.Page
	Accents   []accentOpt
	Themes    []string
	PublicURL string
	Hosts     []string
	Warn      []string
	Error     string
	Blank     pages.SiteEntry
}

// siteView feeds a site as visitors see it; Base is "/s/<slug>/" on the app host and "/" on a custom host.
type siteView struct {
	Lang                   string
	Site                   pages.Site
	Base, Endpoint         string
	Current                pages.SiteEntry
	FrameURL               string
	RefreshMs              int64
	ShownVersion           int
	Query                  string
	Hits                   []pages.SiteHit
	Searched, Missing      bool
	Preview, Empty, IsHome bool
	AssetVersion           string
	Attachments            []siteAttachment
}

type siteHandlers struct {
	pageHandlers
	searches *ratelimit.Limiter
}

func newSiteHandlers(ph pageHandlers) siteHandlers {
	return siteHandlers{ph, ratelimit.New(siteSearchesPerMinute, time.Minute, time.Now)}
}

func staticHandler() http.HandlerFunc {
	static := http.StripPrefix("/static/", http.FileServerFS(staticFiles()))
	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		static.ServeHTTP(w, r)
	}
}

func renderSiteTmpl(w http.ResponseWriter, lang, block string, status int, v any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Add("Vary", "Accept-Language")
	w.WriteHeader(status)
	if err := sitesTmpl.For(lang).ExecuteTemplate(w, block, v); err != nil {
		log.Printf("render %s: %v", block, err)
	}
}

func (h siteHandlers) manage(r *http.Request, title string) sitesView {
	v := sitesView{viewData: h.data(r, title), Themes: pages.SiteThemes}
	for _, a := range pages.SiteAccents {
		v.Accents = append(v.Accents, accentOpt{a, i18n.Phrase(v.Lang, accentLabels[a])})
	}
	v.AssetVersion = assetVersion
	return v
}

func (h siteHandlers) list(w http.ResponseWriter, r *http.Request) {
	h.renderList(w, r, http.StatusOK, "")
}

func (h siteHandlers) renderList(w http.ResponseWriter, r *http.Request, status int, msg string) {
	v := h.manage(r, "nav.sites")
	var err error
	if v.Sites, err = h.d.Pages.Sites(r.Context(), v.User); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Error = msg
	renderSiteTmpl(w, v.Lang, "layout", status, v)
}

func (h siteHandlers) create(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	slug, title := strings.TrimSpace(r.PostFormValue("slug")), r.PostFormValue("title")
	st, err := h.d.Pages.WriteSite(r.Context(), u, 0, pages.SitePatch{Slug: &slug, Title: &title})
	if errors.Is(err, pages.ErrInvalid) {
		h.renderList(w, r, http.StatusBadRequest, i18n.LocalizePage(err, reqLang(r)))
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/sites/"+strconv.FormatInt(st.ID, 10), http.StatusSeeOther)
}

func siteIDOf(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil {
		return 0, pages.ErrNotFound
	}
	return id, nil
}

func (h siteHandlers) edit(w http.ResponseWriter, r *http.Request) {
	h.renderEdit(w, r, http.StatusOK, "")
}

func (h siteHandlers) renderEdit(w http.ResponseWriter, r *http.Request, status int, msg string) {
	v := h.manage(r, "nav.sites")
	id, err := siteIDOf(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	st, err := h.d.Pages.GetSite(r.Context(), v.User, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Edit, v.Error = &st, msg
	v.PublicURL = strings.TrimSuffix(h.d.Cfg.AppOrigin, "/") + "/s/" + st.Slug + "/"
	v.Hosts = h.d.Pages.HostsOf(st.ID)
	if v.MyPages, err = h.d.Pages.List(r.Context(), v.User, pages.ListFilter{Tab: pages.TabMine}); err != nil {
		h.fail(w, r, err)
		return
	}
	for _, e := range st.Entries() {
		o, err := h.d.Pages.PublicLinkOptions(r.Context(), v.User, e.PageID)
		if err != nil && !errors.Is(err, pages.ErrNotFound) {
			h.fail(w, r, err)
			return
		}
		if o.HasPassword || !o.ExpiresAt.IsZero() || !o.OpensAt.IsZero() {
			v.Warn = append(v.Warn, e.Name())
		}
	}
	renderSiteTmpl(w, v.Lang, "layout", status, v)
}

func (h siteHandlers) save(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := siteIDOf(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	f := func(k string) *string {
		if _, ok := r.PostForm[k]; !ok {
			return nil
		}
		s := strings.TrimSpace(r.PostFormValue(k))
		return &s
	}
	if err := r.ParseForm(); err != nil {
		h.fail(w, r, i18n.Wrap(pages.ErrInvalid, "biểu mẫu không đọc được"))
		return
	}
	p := pages.SitePatch{Slug: f("slug"), Title: f("title"), Theme: f("theme"), Accent: f("accent"), Home: f("home")}
	if raw := r.PostFormValue("nav"); raw != "" {
		var nav []pages.SiteNav
		if err := json.Unmarshal([]byte(raw), &nav); err != nil {
			h.fail(w, r, i18n.Wrap(pages.ErrInvalid, "danh sách trang không hợp lệ"))
			return
		}
		p.Nav = &nav
	}
	if err := h.writeSite(r, u, id, p); errors.Is(err, pages.ErrInvalid) {
		h.renderEdit(w, r, http.StatusBadRequest, i18n.LocalizePage(err, reqLang(r)))
		return
	} else if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/sites/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (h siteHandlers) publish(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := siteIDOf(r)
	if err == nil {
		on := r.PostFormValue("on") == "1"
		err = h.writeSite(r, u, id, pages.SitePatch{Published: &on})
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/sites/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
}

func (h siteHandlers) remove(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := siteIDOf(r)
	if err == nil {
		err = h.d.Pages.DeleteSite(r.Context(), u, id)
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/sites", http.StatusSeeOther)
}

func (h siteHandlers) preview(frame bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		id, err := siteIDOf(r)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		st, err := h.d.Pages.PreviewSite(r.Context(), u, id)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		sign := func(e pages.SiteEntry) string {
			tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: e.PageID, Version: e.Version,
				Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL), UserID: u.ID, Session: u.Session, View: true,
				Shell: h.d.Pages.ShellVersion(e.PageID, e.Version)})
			return content.URL(h.d.Cfg.ContentOrigin, content.WithTheme(tok, cmp.Or(st.Theme, pages.SiteThemes[0])), "index.html")
		}
		h.serve(w, r, st, "/sites/"+strconv.FormatInt(id, 10)+"/preview/", frame, true, sign)
	}
}

// public serves a published site: the site pinned to a custom host (hostSite >= 0), or the one named by the path's slug.
func (h siteHandlers) public(hostSite int64, frame bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.siteHeaders(w)
		base, s := "/", r.PathValue("slug")
		var st pages.Site
		var err error
		if hostSite >= 0 {
			st, err = h.d.Pages.PublishedSiteByID(r.Context(), hostSite)
		} else {
			base = "/s/" + s + "/"
			st, err = h.d.Pages.PublishedSite(r.Context(), s)
			if errors.Is(err, pages.ErrNotFound) && h.redirectRenamed(w, r, s, frame) {
				return
			}
		}
		if errors.Is(err, pages.ErrNotFound) {
			renderSiteTmpl(w, i18n.ForRequest(r, ""), "site", http.StatusNotFound, siteView{Missing: true, Base: base, AssetVersion: assetVersion})
			return
		}
		if err != nil {
			log.Printf("site %s: %v", s, err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		sign := func(e pages.SiteEntry) string {
			tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: e.PageID, Version: e.Version,
				Exp: time.Now().Add(h.d.Cfg.ContentTokenTTL), Public: true, LinkGen: st.Gen,
				Shell: h.d.Pages.ShellVersion(e.PageID, e.Version)})
			return content.URL(h.d.Cfg.ContentOrigin, content.WithTheme(tok, cmp.Or(st.Theme, pages.SiteThemes[0])), "index.html")
		}
		h.serve(w, r, st, base, frame, false, sign)
	}
}

// redirectRenamed sends a visitor of a renamed site's old slug to its current address.
func (h siteHandlers) redirectRenamed(w http.ResponseWriter, r *http.Request, old string, frame bool) bool {
	slug, ok, err := h.d.Pages.RenamedSite(r.Context(), old)
	if err != nil {
		log.Printf("site %s: %v", old, err)
	}
	if !ok {
		return false
	}
	target := "/s/" + slug + "/" + r.PathValue("page")
	if frame {
		target += siteFrameSuffix
	}
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	http.Redirect(w, r, target, http.StatusMovedPermanently)
	return true
}

func (h siteHandlers) siteHeaders(w http.ResponseWriter) {
	hd := w.Header()
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("Cache-Control", "no-store")
}

func (h siteHandlers) serve(w http.ResponseWriter, r *http.Request, st pages.Site, base string, frame, preview bool, sign func(pages.SiteEntry) string) {
	v := siteView{Lang: i18n.ForRequest(r, ""), Site: st, Base: base, Preview: preview, AssetVersion: assetVersion}
	rest := r.PathValue("page")
	var e pages.SiteEntry
	var ok bool
	switch rest {
	case "_search":
		if frame {
			http.NotFound(w, r)
			return
		}
		h.search(w, r, v)
		return
	case "":
		e, ok = st.HomeEntry()
		v.IsHome = true
		if !ok && !frame {
			v.Empty = true
			renderSiteTmpl(w, v.Lang, "site", http.StatusOK, v)
			return
		}
	default:
		e, ok = st.Entry(rest)
	}
	if !ok {
		if frame {
			http.Error(w, "page not found", http.StatusNotFound)
			return
		}
		v.Missing = true
		renderSiteTmpl(w, v.Lang, "site", http.StatusNotFound, v)
		return
	}
	if frame {
		writeFrameURL(w, sign(e), e.Version)
		return
	}
	if !preview && h.d.Views != nil {
		h.d.Views.Public(e.PageID)
	}
	v.Current, v.FrameURL = e, sign(e)
	v.Endpoint = base + e.Path() + siteFrameSuffix
	v.RefreshMs, v.ShownVersion = h.d.frameTimes(r.Context(), e.PageID, e.LiveKind, e.Version)
	if !preview {
		v.Attachments = h.siteAttachments(r.Context(), st, e)
	}
	renderSiteTmpl(w, v.Lang, "site", http.StatusOK, v)
}

func (h siteHandlers) search(w http.ResponseWriter, r *http.Request, v siteView) {
	v.Query, v.Searched = strings.TrimSpace(r.URL.Query().Get("q")), true
	if v.Query != "" {
		if !h.searches.Allow(ratelimit.ClientIP(r)) {
			http.Error(w, i18n.Phrase(reqLang(r), "Tìm quá nhanh, hãy đợi một phút."), http.StatusTooManyRequests)
			return
		}
		var err error
		if v.Hits, err = h.d.Pages.SearchSite(r.Context(), v.Site, v.Query, h.d.SiteText); err != nil {
			log.Printf("site search %s: %v", v.Site.Slug, err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
	}
	renderSiteTmpl(w, v.Lang, "site", http.StatusOK, v)
}

func (h siteHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /sites", read(h.list))
	mux.Handle("POST /sites", write(h.create))
	mux.Handle("GET /sites/{sid}", read(h.edit))
	mux.Handle("POST /sites/{sid}", write(h.save))
	mux.Handle("POST /sites/{sid}/publish", write(h.publish))
	mux.Handle("POST /sites/{sid}/delete", write(h.remove))
	mux.Handle("GET /sites/{sid}/preview/{$}", read(h.preview(false)))
	mux.Handle("GET /sites/{sid}/preview/{page}", read(h.preview(false)))
	mux.Handle("GET /sites/{sid}/preview/{page}/frame-url", read(h.preview(true)))
	mux.HandleFunc("GET /s/{slug}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/s/"+r.PathValue("slug")+"/", http.StatusMovedPermanently)
	})
	mux.HandleFunc("GET /s/{slug}/{$}", h.public(-1, false))
	mux.HandleFunc("GET /s/{slug}/{page}", h.public(-1, false))
	mux.HandleFunc("GET /s/{slug}/{page}/frame-url", h.public(-1, true))
}

// hostMux serves one published site at "/" on a custom host, and nothing else of the app.
func (h siteHandlers) hostMux(siteID int64) http.Handler {
	static, page, frame := staticHandler(), h.public(siteID, false), h.public(siteID, true)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/static/") {
			static(w, r)
			return
		}
		rest := strings.TrimPrefix(r.URL.Path, "/")
		name, isFrame := strings.CutSuffix(rest, siteFrameSuffix)
		if strings.Contains(name, "/") {
			http.NotFound(w, r)
			return
		}
		r.SetPathValue("page", name)
		if isFrame {
			frame(w, r)
		} else {
			page(w, r)
		}
	})
}
