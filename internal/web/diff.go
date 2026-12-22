package web

import (
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"teampages/internal/content"
	"teampages/internal/i18n"

	"teampages/internal/auth"
	"teampages/internal/export"
	"teampages/internal/live"
	"teampages/internal/pagediff"
	"teampages/internal/pages"
)

var diffTmpl = perLang(func(lang string) *template.Template {
	return template.Must(template.Must(tmpl[lang]["versions"].Clone()).Funcs(template.FuncMap{"cell": cellText}).
		ParseFS(templateFS, "templates/_diff.html"))
})

var diffStatus = map[string]string{
	"added": "Đã thêm", "removed": "Đã xoá", "changed": "Đã sửa", "moved": "Đã di chuyển", "renamed": "Đã đổi tên",
}

var diffColls = map[string]string{
	"meta": "Thông tin chung", "elements": "Phần tử", "artboards": "Artboard", "components": "Thành phần", "html": "Mã HTML",
	"cards": "Thẻ", "columns": "Cột", "labels": "Nhãn", "fields": "Trường", "responses": "Câu trả lời",
}

type diffView struct {
	Lang     string
	PageID   string
	Res      pagediff.Result
	From, To string
	Empty    bool
	Visual   bool
	Status   map[string]string
	Colls    map[string]string
}

func cellText(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

func sideLabel(kind, v, lang string) string {
	switch {
	case v == live.CurrentSide:
		return i18n.Phrase(lang, "Hiện tại")
	case kind == pagediff.Plain:
		return "v" + v
	}
	return i18n.Phrase(lang, "Bản lưu #{0}", v)
}

func (h pageHandlers) pageDiff(w http.ResponseWriter, r *http.Request) {
	d := h.data(r, "")
	q := r.URL.Query()
	res, err := pagediff.Compare(r.Context(), h.d.Pages, h.d.Live, d.User, r.PathValue("id"), q.Get("from"), q.Get("to"))
	if err != nil {
		h.historyFail(w, r, err)
		return
	}
	v := diffView{Lang: d.Lang, PageID: r.PathValue("id"), Res: res, From: sideLabel(res.Kind, res.From, d.Lang), To: sideLabel(res.Kind, res.To, d.Lang),
		Visual: res.Kind == pagediff.Plain && h.d.Export.Enabled(), Status: diffStatus, Colls: diffColls,
		Empty: len(res.Files)+len(res.Blocks)+len(res.Records) == 0 && (res.Sheet == nil || len(res.Sheet.Tabs)+len(res.Sheet.Cells) == 0)}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := diffTmpl.For(v.Lang).ExecuteTemplate(w, "diff-result", v); err != nil {
		log.Printf("render diff: %v", err)
	}
}

func (h pageHandlers) diffVisual(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodHead {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		http.Error(w, i18n.Phrase(reqLang(r), "Không xuất được từ trang khác"), http.StatusForbidden)
		return
	}
	u, _ := auth.UserFrom(r.Context())
	p, err := h.d.Pages.Get(r.Context(), u, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	a, errA := versionParam(p, r.URL.Query().Get("from"))
	b, errB := versionParam(p, r.URL.Query().Get("to"))
	if err := errors.Join(errA, errB); err != nil {
		h.fail(w, r, err)
		return
	}
	res, err := h.d.Export.CompareVersions(r.Context(), u.ID, p.ID, a, b, func(v int) string {
		return strings.Replace(h.frameURL(p.ID, v, u.ID), "/index.html", content.WithTheme("", "light")+"/index.html", 1)
	})
	if err != nil {
		status, msg := export.Message(err)
		switch status {
		case http.StatusInternalServerError:
			log.Printf("diff visual %s: %v", p.ID, err)
		case http.StatusTooManyRequests, http.StatusServiceUnavailable:
			w.Header().Set("Retry-After", "10")
		}
		http.Error(w, msg, status)
		return
	}
	w.Header().Set("Content-Type", res.MIME)
	w.Header().Set("Content-Length", strconv.Itoa(len(res.Data)))
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(res.Data)
}

func versionParam(p pages.Page, v string) (int, error) {
	if v == live.CurrentSide {
		return p.CurrentVersion, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, i18n.Wrap(pages.ErrInvalid, "phiên bản không hợp lệ")
	}
	return n, nil
}
