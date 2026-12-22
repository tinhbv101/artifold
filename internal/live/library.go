package live

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/content"
)

const (
	maxLibraryItem        = 200 << 10
	maxLibraryItems       = 500
	maxLibraryBytes       = 20 << 20
	maxLibraryName        = 100
	maxPreviewEls         = 40
	maxPreviewPoints      = 200
	libraryPerSecond      = 5
	libraryReadsPerSecond = 10
	maxLibraryPerUser     = 50
)

var (
	errLibraryFull     = errors.New("thư viện nhóm đã đầy, hãy xoá bớt mục cũ")
	errLibraryUserFull = fmt.Errorf("mỗi người lưu tối đa %d mục trong thư viện nhóm, hãy xoá bớt mục cũ", maxLibraryPerUser)
	errLibraryNotFound = errors.New("không tìm thấy mục trong thư viện")
	errLibraryNotYours = errors.New("chỉ người tạo hoặc quản trị viên được xoá mục này")
	errLibraryTooBig   = errors.New("mục thư viện quá lớn")
)

type libraryInvalidError struct{ reason string }

func (e *libraryInvalidError) Error() string { return e.reason }

type LibraryItem struct {
	ID        int64           `json:"id"`
	Name      string          `json:"name"`
	AuthorID  int64           `json:"author_id"`
	Author    string          `json:"author"`
	CreatedAt time.Time       `json:"created_at"`
	CanDelete bool            `json:"can_delete"`
	Preview   json.RawMessage `json:"preview"`
}

type LibraryFull struct {
	ID       int64           `json:"id"`
	Name     string          `json:"name"`
	Elements json.RawMessage `json:"elements"`
}

var previewKeys = []string{"type", "kind", "x", "y", "w", "h", "from", "to", "points", "fromAt", "toAt", "fromRow", "toRow",
	"fromSide", "toSide", "headStart", "headEnd", "color", "fills", "stroke", "strokeWidth", "lineStyle", "rotation", "opacity", "route", "msg"}

func libraryPreview(raw json.RawMessage) (json.RawMessage, error) {
	var els []libraryElement
	if err := json.Unmarshal(raw, &els); err != nil {
		return nil, err
	}
	els = els[:min(len(els), maxPreviewEls)]
	kept := map[string]bool{}
	for _, el := range els {
		kept[el.ID] = true
	}
	out := make([]map[string]any, 0, len(els))
	for _, el := range els {
		var d map[string]json.RawMessage
		if err := json.Unmarshal(el.Data, &d); err != nil {
			return nil, err
		}
		small := map[string]json.RawMessage{}
		for _, k := range previewKeys {
			if v, ok := d[k]; ok {
				small[k] = v
			}
		}
		if !previewEndsKept(small, kept) {
			continue
		}
		if pts, ok := small["points"]; ok && len(pts) > maxPreviewPoints*8 {
			delete(small, "points")
		}
		out = append(out, map[string]any{"id": el.ID, "data": small})
	}
	return json.Marshal(out)
}

func previewEndsKept(d map[string]json.RawMessage, kept map[string]bool) bool {
	for _, end := range []string{"from", "to"} {
		var ref string
		if json.Unmarshal(d[end], &ref) == nil && !kept[ref] {
			return false
		}
	}
	return true
}

type libraryElement struct {
	ID   string          `json:"id"`
	Data json.RawMessage `json:"data"`
}

func validLibrary(name string, raw json.RawMessage) (string, json.RawMessage, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > maxLibraryName {
		return "", nil, &libraryInvalidError{"tên mục cần từ 1 đến 100 ký tự"}
	}
	if len(raw) > maxLibraryItem {
		return "", nil, errLibraryTooBig
	}
	var els []libraryElement
	if json.Unmarshal(raw, &els) != nil || len(els) == 0 || len(els) > MaxRecords {
		return "", nil, &libraryInvalidError{"mục cần một danh sách phần tử"}
	}
	ids := map[string]bool{}
	objs := make([]map[string]json.RawMessage, len(els))
	for i, el := range els {
		d, ok := parseObject(el.Data)
		switch {
		case !ValidID(el.ID) || ids[el.ID]:
			return "", nil, &libraryInvalidError{"mã phần tử không hợp lệ: " + el.ID}
		case !ok:
			return "", nil, &libraryInvalidError{"phần tử " + el.ID + " phải là một object"}
		}
		if err := BoardValidator("elements", el.ID, d); err != nil {
			return "", nil, &libraryInvalidError{el.ID + ": " + err.Error()}
		}
		ids[el.ID], objs[i] = true, d
	}
	for i, d := range objs {
		for _, end := range []string{"from", "to"} {
			var ref string
			if json.Unmarshal(d[end], &ref) == nil && !ids[ref] {
				return "", nil, &libraryInvalidError{"mũi tên " + els[i].ID + " nối tới phần tử ngoài mục"}
			}
		}
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return "", nil, err
	}
	return name, buf.Bytes(), nil
}

func (s *Server) LibraryAdd(ctx context.Context, uid int64, name string, elements json.RawMessage) (int64, error) {
	name, elements, err := validLibrary(name, elements)
	if err != nil {
		return 0, err
	}
	preview, err := libraryPreview(elements)
	if err != nil {
		return 0, err
	}
	res, err := s.store.db.ExecContext(ctx, `INSERT INTO team_library(name, author_id, elements, preview, created_at)
		SELECT ?, ?, ?, ?, ? WHERE (SELECT count(*) FROM team_library) < ?
		AND (SELECT coalesce(sum(length(elements)), 0) FROM team_library) + ? <= ?
		AND (SELECT count(*) FROM team_library WHERE author_id = ?) < ?`,
		name, uid, string(elements), string(preview), s.now().Unix(), maxLibraryItems, len(elements), maxLibraryBytes, uid, maxLibraryPerUser)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, s.libraryFullReason(ctx, uid)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	s.audit(ctx, uid, "library_add", "", map[string]any{"id": id, "name": name})
	return id, nil
}

func (s *Server) libraryFullReason(ctx context.Context, uid int64) error {
	var mine int
	if err := s.store.db.QueryRowContext(ctx, `SELECT count(*) FROM team_library WHERE author_id = ?`, uid).Scan(&mine); err != nil {
		return err
	}
	if mine >= maxLibraryPerUser {
		return errLibraryUserFull
	}
	return errLibraryFull
}

func (s *Server) LibraryList(ctx context.Context, uid int64) ([]LibraryItem, error) {
	admin := s.isAdmin(ctx, uid)
	rows, err := s.store.db.QueryContext(ctx, `SELECT l.id, l.name, l.author_id, coalesce(nullif(u.name, ''), u.email, ''),
		l.created_at, l.preview FROM team_library l LEFT JOIN users u ON u.id = l.author_id ORDER BY l.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []LibraryItem{}
	for rows.Next() {
		var it LibraryItem
		var at int64
		var preview string
		if err := rows.Scan(&it.ID, &it.Name, &it.AuthorID, &it.Author, &at, &preview); err != nil {
			return nil, err
		}
		it.CreatedAt, it.Preview, it.CanDelete = time.Unix(at, 0), json.RawMessage(preview), admin || it.AuthorID == uid
		out = append(out, it)
	}
	return out, rows.Err()
}

func (s *Server) LibraryGet(ctx context.Context, id int64) (LibraryFull, error) {
	it := LibraryFull{ID: id}
	var els string
	err := s.store.db.QueryRowContext(ctx, `SELECT name, elements FROM team_library WHERE id = ?`, id).Scan(&it.Name, &els)
	if errors.Is(err, sql.ErrNoRows) {
		return it, errLibraryNotFound
	}
	it.Elements = json.RawMessage(els)
	return it, err
}

func (s *Server) LibraryDelete(ctx context.Context, uid, id int64) error {
	var author int64
	err := s.store.db.QueryRowContext(ctx, `SELECT author_id FROM team_library WHERE id = ?`, id).Scan(&author)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return errLibraryNotFound
	case err != nil:
		return err
	case author != uid && !s.isAdmin(ctx, uid):
		return errLibraryNotYours
	}
	if _, err = s.store.db.ExecContext(ctx, `DELETE FROM team_library WHERE id = ?`, id); err != nil {
		return err
	}
	s.audit(ctx, uid, "library_delete", "", map[string]any{"id": id})
	return nil
}

func (s *Server) isAdmin(ctx context.Context, uid int64) bool {
	a, ok := s.pages.(interface {
		IsAdmin(ctx context.Context, id int64) (bool, error)
	})
	if !ok {
		return false
	}
	admin, err := a.IsAdmin(ctx, uid)
	if err != nil {
		log.Printf("live library admin %d: %v", uid, err)
	}
	return admin && err == nil
}

func (s *Server) isExternal(ctx context.Context, uid int64) bool {
	a, ok := s.pages.(interface {
		IsExternal(ctx context.Context, id int64) (bool, error)
	})
	if !ok {
		return false
	}
	ext, err := a.IsExternal(ctx, uid)
	return ext || err != nil
}

func (s *Server) library(w http.ResponseWriter, r *http.Request, rawTok, rest string) {
	allow := map[string]string{"library": "GET, POST", "library/item": "GET", "library/delete": "POST"}[rest]
	want := r.Method
	if !slices.Contains(strings.Split(allow, ", "), want) {
		w.Header().Set("Allow", allow)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	lt, err := content.VerifyLive(s.key, rawTok, s.now())
	if err != nil || !lt.Shell {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	_, _, status := s.authorize(r.Context(), lt.PageID, lt.UserID, false)
	if status == 0 && s.isExternal(r.Context(), lt.UserID) {
		status = http.StatusForbidden
	}
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	ctx := r.Context()
	switch {
	case want == http.MethodGet && !s.allow(rateKey{lt.UserID, "\x00library-read", false}, libraryReadsPerSecond):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "thao tác quá nhanh, hãy thử lại"})
	case rest == "library/item":
		id, err := strconv.ParseInt(r.URL.Query().Get("id"), 10, 64)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "thiếu mã mục"})
			return
		}
		it, err := s.LibraryGet(ctx, id)
		if err != nil {
			libraryErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, it)
	case want == http.MethodGet:
		items, err := s.LibraryList(ctx, lt.UserID)
		if err != nil {
			libraryErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"items": items})
	case !s.allow(rateKey{lt.UserID, "\x00library", false}, libraryPerSecond):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "thao tác quá nhanh, hãy thử lại"})
	case rest == "library":
		var body struct {
			Name     string          `json:"name"`
			Elements json.RawMessage `json:"elements"`
		}
		if !decodeBody(w, r, maxLibraryItem+4<<10, &body) {
			return
		}
		id, err := s.LibraryAdd(ctx, lt.UserID, body.Name, body.Elements)
		if err != nil {
			libraryErr(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int64{"id": id})
	default:
		var body struct {
			ID int64 `json:"id"`
		}
		if !decodeBody(w, r, 1<<10, &body) {
			return
		}
		if err := s.LibraryDelete(ctx, lt.UserID, body.ID); err != nil {
			libraryErr(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func libraryErr(w http.ResponseWriter, err error) {
	var invalid *libraryInvalidError
	status := http.StatusInternalServerError
	switch {
	case errors.As(err, &invalid):
		status = http.StatusBadRequest
	case errors.Is(err, errLibraryTooBig):
		status = http.StatusRequestEntityTooLarge
	case errors.Is(err, errLibraryFull), errors.Is(err, errLibraryUserFull):
		status = http.StatusConflict
	case errors.Is(err, errLibraryNotFound):
		status = http.StatusNotFound
	case errors.Is(err, errLibraryNotYours):
		status = http.StatusForbidden
	default:
		log.Printf("live library: %v", err)
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
