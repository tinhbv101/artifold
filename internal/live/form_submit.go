package live

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"regexp"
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
// Visit is the random secret of a visitor's open page: the files they uploaded belong to whoever knows it.
// SentID names the response, so that a repeat of the same one by the same person can be told; "" when the client sends none.
type Submitter struct {
	UserID int64
	Public bool
	Shell  bool
	Visit  string
	SentID string
}

var formSentID = regexp.MustCompile(`^[A-Za-z0-9_-]{16,64}$`)

func (by Submitter) sentID(id string) string {
	if !by.Public {
		return id
	}
	if id == "" || !formVisit.MatchString(by.Visit) {
		return ""
	}
	sum := sha256.Sum256([]byte(by.Visit + ":" + id))
	return hex.EncodeToString(sum[:])
}

// FormSubmit answers one form response with a status and a JSON body.
type FormSubmit func(ctx context.Context, pageID string, by Submitter, answers map[string]json.RawMessage) (int, any)

type formState struct {
	once           sync.Once
	perIP, perUser *ratelimit.Limiter
	submit         FormSubmit
	result         func(ctx context.Context, userID int64, pageID string) (any, error)
	files          formFiles
}

// OnFormSubmit sets the handler of /_live/form-submit; call it before serving.
func (s *Server) OnFormSubmit(fn FormSubmit) { s.form.submit = fn }

// OnFormResult sets the handler of /_live/form-result, which tells a member what they may see of their own marked answers; call it before serving.
func (s *Server) OnFormResult(fn func(ctx context.Context, userID int64, pageID string) (any, error)) {
	s.form.result = fn
}

func (s *Server) formResult(w http.ResponseWriter, r *http.Request, rawTok string) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	by, pageID, _, ok := s.formSubmitter(rawTok)
	if !ok || by.Public || !by.Shell {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	a, status := s.authorizeTitled(r.Context(), pageID, by.UserID, false, 0)
	if status == 0 && (a.kind != formKind || s.form.result == nil) {
		status = http.StatusNotFound
	}
	var out any
	if status == 0 {
		var err error
		if out, err = s.form.result(r.Context(), by.UserID, pageID); err != nil {
			log.Printf("form result %s: %v", pageID, err)
			status = http.StatusInternalServerError
		}
	}
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, out)
}

// formPost answers the preflight and refuses anything but a post by someone who may see the form.
func (s *Server) formPost(w http.ResponseWriter, r *http.Request, rawTok string) (Submitter, string, bool) {
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "POST")
		w.WriteHeader(http.StatusNoContent)
		return Submitter{}, "", false
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return Submitter{}, "", false
	}
	by, pageID, linkGen, ok := s.formSubmitter(rawTok)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return Submitter{}, "", false
	}
	a, status := s.authorizeTitled(r.Context(), pageID, by.UserID, by.Public, linkGen)
	switch {
	case status == http.StatusForbidden:
		writeJSON(w, status, map[string]string{"error": s.say(r, by.UserID, "liên kết đã hết hạn hoặc bạn không còn quyền xem biểu mẫu — hãy tải lại trang")})
	case status != 0:
		writeJSON(w, status, map[string]string{"error": statusText[status]})
	case a.kind != formKind || s.form.submit == nil:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": s.say(r, by.UserID, "trang này không phải biểu mẫu")})
	default:
		return by, pageID, true
	}
	return Submitter{}, "", false
}

func (s *Server) formSubmit(w http.ResponseWriter, r *http.Request, rawTok string) {
	by, pageID, ok := s.formPost(w, r, rawTok)
	if !ok {
		return
	}
	s.form.once.Do(func() {
		s.form.perIP = ratelimit.New(formPerIPMinute, time.Minute, s.now)
		s.form.perUser = ratelimit.New(formPerUserMinute, time.Minute, s.now)
	})
	if !s.formAllow(w, r, by, pageID, s.form.perUser, s.form.perIP) {
		return
	}
	var body struct {
		Answers map[string]json.RawMessage `json:"answers"`
		Visit   string                     `json:"visit"`
		ID      string                     `json:"id"`
	}
	if !decodeBody(w, r, maxFormBody, &body) {
		return
	}
	if body.ID != "" && !formSentID.MatchString(body.ID) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": s.say(r, by.UserID, "mã thao tác không hợp lệ")})
		return
	}
	by.Visit = body.Visit
	by.SentID = by.sentID(body.ID)
	code, out := s.form.submit(r.Context(), pageID, by, body.Answers)
	s.formReply(w, r, by, code, out)
}

func (s *Server) formAllow(w http.ResponseWriter, r *http.Request, by Submitter, pageID string, perUser, perIP *ratelimit.Limiter) bool {
	limiter, key := perUser, strconv.FormatInt(by.UserID, 10)+"|"+pageID
	if by.Public {
		limiter, key = perIP, ratelimit.ClientIP(r)+"|"+pageID
	}
	if limiter.Allow(key) {
		return true
	}
	writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, by.UserID, "bạn gửi quá nhanh, hãy đợi một phút rồi thử lại")})
	return false
}

func (s *Server) formReply(w http.ResponseWriter, r *http.Request, by Submitter, code int, out any) {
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
