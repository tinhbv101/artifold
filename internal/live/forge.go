package live

import (
	"context"
	"net/http"

	"teampages/internal/content"
)

const maxForgeBody = 4 << 10

// ForgeFunc answers /_live/forge for a member who can view pageID: GET lists cached PR/MR statuses, POST refreshes a card's.
type ForgeFunc func(ctx context.Context, uid int64, pageID string, r *http.Request) (int, any)

// OnForge sets the handler of /_live/forge; call it before serving.
func (s *Server) OnForge(fn ForgeFunc) { s.forgeFn = fn }

func (s *Server) forge(w http.ResponseWriter, r *http.Request, rawTok string) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	now := s.now()
	var uid int64
	var pageID string
	if lt, err := content.VerifyLive(s.key, rawTok, now); err == nil {
		if lt.Shell {
			uid, pageID = lt.UserID, lt.PageID
		}
	} else if ct, err := content.Verify(s.key, rawTok, now); err == nil && ct.Shell && !ct.Public && !ct.Render && ct.Snapshot == 0 && (!ct.View || r.Method == http.MethodGet) {
		uid, pageID = ct.UserID, ct.PageID
	}
	if uid == 0 {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	_, _, _, status := s.authorizeTitled(r.Context(), pageID, uid, false, 0)
	if status == 0 && s.isExternal(r.Context(), uid) {
		status = http.StatusForbidden
	}
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	if s.forgeFn == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxForgeBody)
	status, body := s.forgeFn(r.Context(), uid, pageID, r)
	writeJSON(w, status, body)
}
