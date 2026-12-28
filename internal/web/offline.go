package web

import (
	"cmp"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strconv"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/push"
	"teampages/internal/thumbs"
)

const offlineCSP = "default-src 'none'; style-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

const removeWorker = `"use strict";
self.addEventListener("install", function (event) { event.waitUntil(self.skipWaiting()); });
self.addEventListener("activate", function (event) {
  var removed = caches.keys().then(function (names) {
    return Promise.all(names.filter(function (n) { return n.startsWith("artifold-"); }).map(function (n) { return caches.delete(n); }));
  }), limit = new Promise(function (done) { setTimeout(done, 3000); });
  event.waitUntil(Promise.race([removed, limit]).finally(function () { return self.registration.unregister(); }));
});
`

const manifest = `{"name":"Artifold","short_name":"Artifold","id":"/","start_url":"/","scope":"/","display":"standalone","background_color":"#f7f7f8","theme_color":"#f7f7f8",` +
	`"icons":[{"src":"/static/icon-192.png","sizes":"192x192","type":"image/png","purpose":"any"},` +
	`{"src":"/static/icon-512.png","sizes":"512x512","type":"image/png","purpose":"any"},` +
	`{"src":"/static/icon-maskable-512.png","sizes":"512x512","type":"image/png","purpose":"maskable"}]}`

var workerScript = func() []byte {
	b, err := fs.ReadFile(staticFiles(), "sw.js")
	if err != nil {
		panic(err)
	}
	return append([]byte(`var VERSION = "`+assetVersion+"\";\n"), b...)
}()

type workerView struct {
	User string
	Off  bool
}

type offlineView struct {
	SavedAt string
	Nodes   []offlineNode
	Picture template.URL
}

type offlineNode struct {
	Kind  string
	Level int
	Runs  []doc.Run
	Items []offlineItem
	Rows  [][][]doc.Run
	Src   template.URL
	Alt   string
	Tone  string
	Lang  string
	Open  bool
	Nodes []offlineNode
	// Status and Day are the facts of a decision.
	Status string
	Day    time.Time
}

type offlineItem struct {
	Runs    []doc.Run
	Checked bool
	Who     string
	Due     time.Time
}

type offlineHandlers struct{ pageHandlers }

func (h offlineHandlers) routes(mux *http.ServeMux, read func(http.HandlerFunc) http.Handler) {
	mux.HandleFunc("GET /sw", h.worker)
	mux.HandleFunc("GET /sw.js", h.worker)
	mux.HandleFunc("GET /manifest.webmanifest", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/manifest+json")
		_, _ = w.Write([]byte(manifest))
	})
	if h.d.Cfg.OfflineOff {
		return
	}
	mux.Handle("GET /offline", read(h.shell))
	mux.Handle("GET /offline/pages", read(h.list))
	mux.Handle("GET /offline/a/{id}", read(h.copy))
	mux.Handle("GET /activity/new", read(h.news))
}

func (h offlineHandlers) worker(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	body := workerScript
	if h.d.Cfg.OfflineOff {
		body = []byte(removeWorker)
	}
	_, _ = w.Write(body)
}

func (h pageHandlers) workerFor(u auth.User) *workerView {
	v := &workerView{Off: h.d.Cfg.OfflineOff}
	if u.ID != 0 && !u.External && !v.Off {
		v.User = h.offlineKey(u.ID)
	}
	return v
}

func (h pageHandlers) offlineKey(uid int64) string {
	m := hmac.New(sha256.New, h.d.Cfg.SigningKey)
	fmt.Fprintf(m, "offline:%d", uid)
	return hex.EncodeToString(m.Sum(nil))[:16]
}

func (h offlineHandlers) shell(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	render(w, "offline", "offline-list", http.StatusOK, h.data(r, "offline.title"))
}

func (h offlineHandlers) list(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	kept, err := h.d.Pages.OfflinePages(r.Context(), u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	type entry struct {
		ID    string `json:"id"`
		Title string `json:"title"`
		Rev   string `json:"rev"`
		Used  int64  `json:"used"`
	}
	out := []entry{}
	for _, p := range kept {
		rev, err := h.revision(r, u, p.Page)
		if errors.Is(err, pages.ErrNotFound) {
			continue
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		out = append(out, entry{p.ID, p.Title, rev, p.Used.UnixMilli()})
	}
	writeFrameJSON(w, map[string]any{"user": h.offlineKey(u.ID), "pages": out})
}

func (h offlineHandlers) revision(r *http.Request, u auth.User, p pages.Page) (string, error) {
	var state int64
	if p.LiveKind == doc.Kind.Name {
		_, seq, err := h.d.Live.Visible(r.Context(), u.ID, p.ID, p.LiveKind)
		if errors.Is(err, live.ErrNotLive) {
			err = pages.ErrNotFound
		}
		if err != nil {
			return "", err
		}
		state = seq
	} else if h.d.Thumbs != nil {
		state = h.d.Thumbs.Rev(p.ID, p.CurrentVersion, p.LiveKind != "")
	}
	if state == 0 && p.LiveKind != doc.Kind.Name {
		return "", pages.ErrNotFound
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s %s %s %d %d %s", assetVersion, reqLang(r), u.Theme, p.CurrentVersion, state, p.Title))
	return hex.EncodeToString(sum[:8]), nil
}

func (h offlineHandlers) copy(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	p, err := h.d.Pages.Offline(r.Context(), v.User.ID, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Page, v.Title, v.Offline = p, p.Title, &offlineView{SavedAt: savedAt(v.Lang, r.URL.Query().Get("tz"))}
	if p.LiveKind == doc.Kind.Name {
		view, err := h.d.Live.View(r.Context(), v.User.ID, p.ID, p.LiveKind)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		viewers, err := h.d.Pages.Viewers(r.Context(), p.ID)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		names := map[int64]string{}
		for _, u := range viewers {
			names[u.ID] = u.Name
		}
		v.Offline.Nodes = offlineNodes(doc.Load(view.Records).Blocks(), names)
	} else if v.Offline.Picture, err = h.picture(p); err != nil {
		h.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Security-Policy", offlineCSP)
	w.Header().Set("Cache-Control", "no-store")
	render(w, "offline", "offline-copy", http.StatusOK, v)
}

func savedAt(lang, zone string) string {
	loc, err := time.LoadLocation(zone)
	if zone == "" || err != nil {
		return time.Now().UTC().Format(whenLayouts[lang]) + " UTC"
	}
	return time.Now().In(loc).Format(whenLayouts[lang])
}

func (h offlineHandlers) picture(p pages.Page) (template.URL, error) {
	path := thumbs.Path(h.d.Cfg.DataDir, p.ID, p.CurrentVersion)
	if p.LiveKind != "" {
		path = thumbs.LivePath(h.d.Cfg.DataDir, p.ID)
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", pages.ErrNotFound
	}
	if err != nil {
		return "", err
	}
	return template.URL("data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(b)), nil
}

var offlineTones = map[string]string{"note": "Ghi chú", "tip": "Mẹo", "warning": "Cảnh báo", "danger": "Nguy hiểm", doc.DecisionTone: "Quyết định"}

func offlineNodes(blocks []doc.Block, names map[int64]string) []offlineNode {
	var out []offlineNode
	for i := 0; i < len(blocks); i++ {
		b := blocks[i]
		n := offlineNode{Kind: b.Type, Level: b.Level, Runs: doc.BaseRuns(b.Runs), Rows: b.Rows, Alt: b.Alt, Tone: offlineTones[b.Tone], Lang: b.Lang}
		switch b.Type {
		case "heading":
			if b.Fold == "" {
				break
			}
			rest := blocks[i+1:]
			end := slices.IndexFunc(rest, func(x doc.Block) bool { return x.Type == "heading" && x.Level <= b.Level })
			if end < 0 {
				end = len(rest)
			}
			n = offlineNode{Kind: "fold", Open: b.Fold == "open", Alt: doc.PlainText(n.Runs), Nodes: offlineNodes(rest[:end], names)}
			i += end
		case "bullet", "number", "check":
			item := offlineItem{Runs: n.Runs, Checked: b.Checked == 1}
			if b.Type == "check" {
				item.Who = names[b.Who]
				item.Due, _ = time.Parse(time.DateOnly, b.Due)
			}
			if last := len(out) - 1; last >= 0 && out[last].Kind == b.Type {
				out[last].Items = append(out[last].Items, item)
				continue
			}
			n.Items = []offlineItem{item}
		case "quote":
			if b.IsDecision() {
				n.Status = b.StatusNow()
				n.Day, _ = time.Parse(time.DateOnly, b.Due)
			}
		case "image":
			if live.ValidImageSrc(b.Src) {
				n.Src = template.URL(b.Src)
			}
		case "toc":
			continue
		}
		out = append(out, n)
	}
	return out
}

func (h offlineHandlers) news(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	mark := r.URL.Query().Get("after")
	after, err := strconv.ParseInt(mark, 10, 64)
	if mark != "" && err != nil {
		http.Error(w, i18n.T(reqLang(r), "error.internal"), http.StatusBadRequest)
		return
	}
	items, _, err := h.d.Notify.Feed(r.Context(), h.d.Pages, h.d.Auth, u.ID, 0, activityLimit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	type note struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
		Body  string `json:"body"`
		URL   string `json:"url"`
	}
	last, out := after, []note{}
	for _, n := range items {
		last = max(last, n.ID)
		if mark == "" || n.ID <= after || n.Read || len(out) == maxNews {
			continue
		}
		title, body := push.Text(reqLang(r), n.Note, n.PageTitle, n.ActorName)
		body = cmp.Or(notify.OwnerText(reqLang(r), n.Note, n.ActorName), notify.BulkText(reqLang(r), n.Note, n.ActorName), body)
		out = append(out, note{n.ID, title, body, activityHref(n)})
	}
	writeFrameJSON(w, map[string]any{"user": h.offlineKey(u.ID), "last": last, "items": out})
}

const maxNews = 5
