package live

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
	"teampages/internal/runtimes"
)

// serveDraft answers /_live/draft/{stream,ops,start,publish,discard} for the token's own user.
func (s *Server) serveDraft(w http.ResponseWriter, r *http.Request, rawTok, action string) {
	method := map[string]string{"stream": http.MethodGet, "ops": http.MethodPost, "start": http.MethodPost,
		"publish": http.MethodPost, "discard": http.MethodPost}[action]
	switch {
	case method == "":
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	case r.Method == http.MethodOptions:
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
		w.WriteHeader(http.StatusNoContent)
	case r.Method != method:
		w.Header().Set("Allow", method)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	case action == "stream":
		s.draftStream(w, r, rawTok)
	default:
		lt, err := content.VerifyLive(s.key, rawTok, s.now())
		if err != nil || !lt.Shell {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
			return
		}
		s.draftPost(w, r, lt, action)
	}
}

func (s *Server) draftPost(w http.ResponseWriter, r *http.Request, lt content.LiveToken, action string) {
	ctx := r.Context()
	var body struct {
		Ops   []Op                 `json:"ops"`
		Picks map[string]DraftPick `json:"picks"`
	}
	if r.ContentLength != 0 && !decodeBody(w, r, maxBody, &body) {
		return
	}
	switch action {
	case "start":
		d, err := s.DraftStart(ctx, lt.UserID, lt.PageID)
		if s.draftFail(w, r, lt.UserID, lt.PageID, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"seq": d.Seq, "base_seq": d.BaseSeq})
	case "ops":
		res, err := s.DraftWrite(ctx, lt.UserID, lt.PageID, body.Ops)
		if s.draftFail(w, r, lt.UserID, lt.PageID, err) {
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"seq": res.Seq, "skipped": res.Skipped, "skipped_ops": res.SkippedOps})
	case "publish":
		seq, dropped, err := s.DraftPublish(ctx, lt.UserID, lt.PageID, body.Picks)
		if s.draftFail(w, r, lt.UserID, lt.PageID, err) {
			return
		}
		if dropped == nil {
			dropped = []string{}
		}
		writeJSON(w, http.StatusOK, map[string]any{"seq": seq, "dropped": dropped})
	default:
		if s.draftFail(w, r, lt.UserID, lt.PageID, s.DraftDiscard(ctx, lt.UserID, lt.PageID)) {
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// draftFail writes the response for err and reports whether there was one.
func (s *Server) draftFail(w http.ResponseWriter, r *http.Request, uid int64, pageID string, err error) bool {
	var refused *RefusedError
	var conflict *ConflictError
	var drafts *DraftConflictError
	switch {
	case err == nil:
		return false
	case errors.As(err, &drafts):
		writeJSON(w, http.StatusConflict, map[string]any{"error": s.say(r, uid, drafts.Error()), "conflicts": drafts.Conflicts})
	case errors.Is(err, ErrNoDraft):
		writeJSON(w, http.StatusNotFound, map[string]any{"error": s.say(r, uid, err.Error()), "nodraft": true})
	case errors.Is(err, pages.ErrForbidden), errors.Is(err, pages.ErrNotFound):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": s.say(r, uid, "chỉ người có quyền sửa mới dùng được bản nháp")})
	case errors.Is(err, ErrNotLive):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": s.say(r, uid, "trang này không có bản nháp")})
	case errors.Is(err, ErrRate):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, uid, err.Error())})
	case errors.As(err, &refused):
		ids := refused.IDs
		if ids == nil {
			ids = []string{}
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": s.say(r, uid, refused.Reason), "refused": ids})
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": s.say(r, uid, ErrConflict.Error()), "refused": []string{conflict.ID}, "conflict": true})
	case errors.Is(err, ErrLimit):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": s.say(r, uid, err.Error())})
	default:
		log.Printf("live draft %s: %v", pageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": s.say(r, uid, statusText[http.StatusInternalServerError])})
	}
	return true
}

// draftUser gives the live token of a draft stream and accepts a member's content token or a live token of a page without its author's own script; public, view-only, render and snapshot tokens never open a draft.
func (s *Server) draftUser(rawTok string, now time.Time) (content.LiveToken, bool) {
	if lt, err := content.VerifyLive(s.key, rawTok, now); err == nil {
		if lt.Session != 0 {
			lt.Exp = now.Add(LiveTokenTTL)
		}
		return lt, lt.Shell
	}
	ct, err := content.Verify(s.key, rawTok, now)
	if err != nil || !ct.Shell || ct.Public || ct.View || ct.Render || ct.Snapshot > 0 || ct.UserID <= 0 {
		return content.LiveToken{}, false
	}
	return content.LiveToken{PageID: ct.PageID, UserID: ct.UserID, Session: ct.Session, Exp: now.Add(LiveTokenTTL), Shell: true}, true
}

// draftStream sends the caller's draft as a hello, then pings until access to it is lost; drafts get no batches.
func (s *Server) draftStream(w http.ResponseWriter, r *http.Request, rawTok string) {
	ctx := r.Context()
	lt, ok := s.draftUser(rawTok, s.now())
	pageID, uid := lt.PageID, lt.UserID
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	_, k, err := s.draftPage(ctx, uid, pageID)
	if s.draftFail(w, r, uid, pageID, err) {
		return
	}
	d, applied, err := s.store.draftWith(ctx, pageID, uid, s.now(), r.URL.Query().Get("sent"))
	if s.draftFail(w, r, uid, pageID, err) {
		return
	}
	a, err := s.author(ctx, uid)
	if s.draftFail(w, r, uid, pageID, err) {
		return
	}
	release, ok := s.acquireStream(pageID, uid, false)
	if !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, uid, "quá nhiều kết nối tới trang này")})
		return
	}
	defer release()
	c := NewClient(a, true, false)
	h := hello{Seq: d.Seq, Snapshot: &d.Records, Now: s.now().UnixMilli(), Draft: true, Applied: applied, Merge: k.Merge != nil, Build: runtimes.Build,
		LiveToken: content.SignLive(s.key, lt),
		Me:        self{ID: a.ID, Name: a.Name, Color: colorFor(a.ID), CanEdit: true, CanDraft: true, Client: c.ID}}
	data, err := json.Marshal(h)
	if s.draftFail(w, r, uid, pageID, err) {
		return
	}
	rc := startSSE(w)
	if s.sendEvent(w, rc, "hello", data) != nil {
		return
	}
	tick := time.NewTicker(s.ping)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if !s.draftAlive(ctx, uid, pageID) || s.send(w, rc, []byte(": ping\n\n")) != nil {
				return
			}
		}
	}
}

func (s *Server) draftAlive(ctx context.Context, uid int64, pageID string) bool {
	_, _, err := s.draftPage(ctx, uid, pageID)
	return err == nil && s.HasDraft(ctx, uid, pageID)
}
