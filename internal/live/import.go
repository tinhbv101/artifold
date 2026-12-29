package live

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
)

const maxImportBody = 5 << 20

// Imported tells what a file added and what was left out of it: MaxRows, MaxCols and MaxSheets are set to the limit that cut
// the file, Unread counts the values that did not fit their column and Long the
// texts cut for their length.
type Imported struct {
	Tab       string `json:"tab,omitempty"`
	Rows      int    `json:"rows,omitempty"`
	MaxRows   int    `json:"max_rows,omitempty"`
	MaxCols   int    `json:"max_cols,omitempty"`
	MaxSheets int    `json:"max_sheets,omitempty"`
	Unread    int    `json:"unread,omitempty"`
	Long      int    `json:"long,omitempty"`
}

var importSlots = make(chan struct{}, 2)

func (s *Server) importFile(w http.ResponseWriter, r *http.Request, rawTok string) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	lt, may, ok := s.writer(w, r, rawTok)
	if !ok {
		return
	}
	k := s.kinds[may.kind]
	switch {
	case !may.canEdit:
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "bạn chỉ có quyền xem"})
		return
	case may.locked:
		s.sayRefused(w, r, lt.UserID, errLocked())
		return
	case k.Import == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	case !s.allow(rateKey{lt.UserID, lt.PageID, false}, batchesPerSecond):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "thao tác quá nhanh, hãy thử lại"})
		return
	}
	file, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxImportBody))
	if err != nil {
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "tệp quá lớn (tối đa 5 MB)"})
		return
	}
	select {
	case importSlots <- struct{}{}:
		defer func() { <-importSlots }()
	default:
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "máy chủ đang bận nhập tệp, hãy thử lại sau ít giây"})
		return
	}
	build, err := k.Import(file)
	var refused *RefusedError
	if errors.As(err, &refused) {
		writeJSON(w, http.StatusConflict, map[string]any{"error": refused.Reason})
		return
	} else if err != nil {
		log.Printf("live import %s: %v", lt.PageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	a, err := s.author(r.Context(), lt.UserID)
	if err != nil {
		log.Printf("live user %d: %v", lt.UserID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	prefix := make([]byte, 4)
	if _, err := rand.Read(prefix); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	var added Imported
	seq, err := s.edit(r.Context(), lt.PageID, k, a, k.MaxRecords+1, func(_ int64, recs []Record) ([]Op, error) {
		n := 0
		ops, done, err := build(recs, func() string { n++; return "x" + hex.EncodeToString(prefix) + ":" + strconv.Itoa(n) })
		added = done
		return ops, err
	})
	switch {
	case errors.As(err, &refused):
		s.sayRefused(w, r, lt.UserID, refused)
	case errors.Is(err, ErrLimit):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
	case err != nil:
		log.Printf("live import %s: %v", lt.PageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
	default:
		writeJSON(w, http.StatusOK, struct {
			Seq int64 `json:"seq"`
			Imported
		}{seq, added})
	}
}
