package live

import (
	"errors"
	"log"
	"net/http"
	"slices"

	"teampages/internal/content"
	"teampages/internal/pages"
)

// refs answers GET _live/refs?page=<id> for a member's frame: the RefColls records of another page of the same kind
// that the member can view now, so relations show what this reader may see.
func (s *Server) refs(w http.ResponseWriter, r *http.Request, rawTok string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	pageID, uid, ok := s.refsReader(rawTok)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	target := r.URL.Query().Get("page")
	if !pages.ValidPageID(target) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mã trang không hợp lệ"})
		return
	}
	kind, _, status := s.authorize(r.Context(), pageID, uid, false)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	k := s.kinds[kind]
	if len(k.RefColls) == 0 {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": statusText[http.StatusNotFound]})
		return
	}
	p, err := s.pages.Access(r.Context(), uid, target)
	switch {
	case errors.Is(err, pages.ErrNotFound), errors.Is(err, pages.ErrForbidden), err == nil && (p.LiveKind != k.Name || p.DeletedAt != nil):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	case err != nil:
		log.Printf("live refs %s: %v", target, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	if err := s.SeedIfEmpty(r.Context(), k, target, p.CurrentVersion); err != nil {
		log.Printf("live seed %s: %v", target, err)
	}
	_, recs, err := s.store.Snapshot(r.Context(), target)
	if err != nil {
		log.Printf("live refs %s: %v", target, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	out := []Record{}
	for _, rec := range recs {
		if !rec.Deleted && slices.Contains(k.RefColls, rec.Coll) {
			out = append(out, rec)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"title": p.Title, "records": out})
}

func (s *Server) refsReader(rawTok string) (pageID string, uid int64, ok bool) {
	if lt, err := content.VerifyLive(s.key, rawTok, s.now()); err == nil {
		return lt.PageID, lt.UserID, lt.Shell
	}
	ct, err := content.Verify(s.key, rawTok, s.now())
	if err != nil || !ct.Shell || ct.Snapshot > 0 || ct.Public || ct.Render || ct.UserID == 0 {
		return "", 0, false
	}
	return ct.PageID, ct.UserID, true
}
