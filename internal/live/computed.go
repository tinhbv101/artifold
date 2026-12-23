package live

import (
	"context"
	"errors"
	"log"
	"net/http"

	"teampages/internal/content"
	"teampages/internal/ratelimit"
)

const computedPerSecond = 10

// ComputeFunc answers GET _live/computed with data a kind derives from other pages. uid is the member reading;
// for public links and thumbnails it is the page owner and public is set. ErrNotLive answers 404,
// ErrRate 429.
type ComputeFunc func(ctx context.Context, pageID, kind string, uid int64, public bool) (any, error)

// OnCompute sets the computed-data handler; call it before serving.
func (s *Server) OnCompute(fn ComputeFunc) { s.computeFn = fn }

func (s *Server) computed(w http.ResponseWriter, r *http.Request, rawTok string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if s.computeFn == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": statusText[http.StatusNotFound]})
		return
	}
	ctx := r.Context()
	pageID, uid, public, linkGen, ok := s.computeReader(rawTok)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	reader := ""
	if public {
		reader = ratelimit.ClientIP(r)
	}
	if !s.allow(rateKey{uid, "\x00computed|" + reader + "|" + pageID, false}, computedPerSecond) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, uid, "thao tác quá nhanh, hãy thử lại")})
		return
	}
	kind, _, _, status := s.authorizeTitled(ctx, pageID, uid, public && uid == 0, linkGen)
	if status == 0 && public && uid == 0 {
		owner, _, err := s.pages.OwnerVersion(ctx, pageID)
		if err != nil {
			log.Printf("live computed %s: %v", pageID, err)
			status = http.StatusInternalServerError
		}
		uid = owner
	}
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	out, err := s.computeFn(ctx, pageID, kind, uid, public)
	switch {
	case errors.Is(err, ErrNotLive):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": statusText[http.StatusNotFound]})
	case errors.Is(err, ErrRate):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, uid, ErrRate.Error())})
	case err != nil:
		log.Printf("live computed %s: %v", pageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

// computeReader names who reads: a member (live or content token), a public-link viewer (uid 0), or the owner a
// thumbnail renders for; the last two read as public. A token a page author's script may hold reads nothing.
func (s *Server) computeReader(rawTok string) (pageID string, uid int64, public bool, linkGen int64, ok bool) {
	if lt, err := content.VerifyLive(s.key, rawTok, s.now()); err == nil {
		return lt.PageID, lt.UserID, false, 0, lt.Shell
	}
	ct, err := content.Verify(s.key, rawTok, s.now())
	switch {
	case err != nil || !ct.Shell || ct.Snapshot > 0:
		return "", 0, false, 0, false
	case ct.Render:
		return ct.PageID, ct.RenderFor, true, 0, true
	case ct.Public:
		return ct.PageID, 0, true, ct.LinkGen, true
	case ct.UserID > 0:
		return ct.PageID, ct.UserID, false, 0, true
	}
	return "", 0, false, 0, false
}
