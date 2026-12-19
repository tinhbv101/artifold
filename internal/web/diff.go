package web

import (
	"errors"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/export"
	"teampages/internal/live"
	"teampages/internal/pagediff"
	"teampages/internal/pages"
)

var diffTmpl = template.Must(template.Must(tmpl["versions"].Clone()).Funcs(template.FuncMap{"cell": cellText}).
	ParseFS(templateFS, "templates/_diff.html"))

var diffStatus = map[string]string{
	"added": "Đã thêm", "removed": "Đã xoá", "changed": "Đã sửa", "moved": "Đã di chuyển", "renamed": "Đã đổi tên",
}

var diffColls = map[string]string{
	"meta": "Thông tin chung", "elements": "Phần tử", "artboards": "Artboard", "components": "Thành phần", "html": "Mã HTML",
	"cards": "Thẻ", "columns": "Cột", "labels": "Nhãn", "fields": "Trường", "responses": "Câu trả lời",
}

type diffView struct {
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

func sideLabel(kind, v string) string {
	switch {
	case v == live.CurrentSide:
		return "Hiện tại"
	case kind == pagediff.Plain:
		return "v" + v
	}
	return "Bản lưu #" + v
}

func (h pageHandlers) pageDiff(w http.ResponseWriter, r *http.Request) {
	d := h.data(r, "")
	q := r.URL.Query()
	res, err := pagediff.Compare(r.Context(), h.d.Pages, h.d.Live, d.User, r.PathValue("id"), q.Get("from"), q.Get("to"))
	if err != nil {
		h.historyFail(w, r, err)
		return
	}
	v := diffView{PageID: r.PathValue("id"), Res: res, From: sideLabel(res.Kind, res.From), To: sideLabel(res.Kind, res.To),
		Visual: res.Kind == pagediff.Plain && h.d.Export.Enabled(), Status: diffStatus, Colls: diffColls,
		Empty: len(res.Files)+len(res.Blocks)+len(res.Records) == 0 && (res.Sheet == nil || len(res.Sheet.Tabs)+len(res.Sheet.Cells) == 0)}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := diffTmpl.ExecuteTemplate(w, "diff-result", v); err != nil {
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
		http.Error(w, "Không xuất được từ trang khác", http.StatusForbidden)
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
	res, err := h.d.Export.CompareVersions(r.Context(), u.ID, p.ID, a, b, func(v int) string { return h.frameURL(p.ID, v, u.ID) })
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
		return 0, fmt.Errorf("%w: phiên bản không hợp lệ", pages.ErrInvalid)
	}
	return n, nil
}
