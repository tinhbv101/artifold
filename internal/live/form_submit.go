package live

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"teampages/internal/content"
	"teampages/internal/ratelimit"
)

const (
	formKind          = "form"
	formPerIPMinute   = 5
	formPerUserMinute = 10
	maxFormBody       = 512 << 10
)

// Submitter is who sends a form response: a member, or a public-link visitor who stays anonymous. Shell is the live
// token's claim that no page author's script holds it; without it the member may not have sent the response themselves.
type Submitter struct {
	UserID int64
	Public bool
	Shell  bool
}

// FormSubmit answers one form response with a status and a JSON body.
type FormSubmit func(ctx context.Context, pageID string, by Submitter, answers map[string]json.RawMessage) (int, any)

type formState struct {
	once           sync.Once
	perIP, perUser *ratelimit.Limiter
	submit         FormSubmit
}

// OnFormSubmit sets the handler of /_live/form-submit; call it before serving.
func (s *Server) OnFormSubmit(fn FormSubmit) { s.form.submit = fn }

func (s *Server) formSubmit(w http.ResponseWriter, r *http.Request, rawTok string) {
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	by, pageID, linkGen, ok := s.formSubmitter(rawTok)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	kind, _, _, status := s.authorizeTitled(r.Context(), pageID, by.UserID, by.Public, linkGen)
	switch {
	case status == http.StatusForbidden:
		writeJSON(w, status, map[string]string{"error": s.say(r, by.UserID, "liên kết đã hết hạn hoặc bạn không còn quyền xem biểu mẫu — hãy tải lại trang")})
		return
	case status != 0:
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	case kind != formKind || s.form.submit == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": s.say(r, by.UserID, "trang này không phải biểu mẫu")})
		return
	}
	s.form.once.Do(func() {
		s.form.perIP = ratelimit.New(formPerIPMinute, time.Minute, s.now)
		s.form.perUser = ratelimit.New(formPerUserMinute, time.Minute, s.now)
	})
	limiter, key := s.form.perUser, strconv.FormatInt(by.UserID, 10)+"|"+pageID
	if by.Public {
		limiter, key = s.form.perIP, ratelimit.ClientIP(r)+"|"+pageID
	}
	if !limiter.Allow(key) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, by.UserID, "bạn gửi quá nhanh, hãy đợi một phút rồi thử lại")})
		return
	}
	var body struct {
		Answers map[string]json.RawMessage `json:"answers"`
	}
	if !decodeBody(w, r, maxFormBody, &body) {
		return
	}
	code, out := s.form.submit(r.Context(), pageID, by, body.Answers)
	if reply, ok := out.(map[string]any); ok {
		out = s.sayFields(r, by.UserID, reply)
	}
	writeJSON(w, code, out)
}

// formSubmitter reads a member live token or a public-link token. Member content tokens are refused, as on ops: view-only
// frames never get a live token, so they cannot answer in the member's name. A public token never names a user.
func (s *Server) formSubmitter(rawTok string) (Submitter, string, int64, bool) {
	now := s.now()
	if lt, err := content.VerifyLive(s.key, rawTok, now); err == nil {
		return Submitter{UserID: lt.UserID, Shell: lt.Shell}, lt.PageID, 0, true
	}
	ct, err := content.Verify(s.key, rawTok, now)
	if err != nil || !ct.Public || ct.Render || ct.Snapshot > 0 {
		return Submitter{}, "", 0, false
	}
	return Submitter{Public: true}, ct.PageID, ct.LinkGen, true
}
