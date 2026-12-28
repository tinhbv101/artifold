package live

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"slices"
	"sync"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const guestLivePerMinute = 5

type guestState struct {
	once      sync.Once
	lim       *ratelimit.Limiter
	perLink   *ratelimit.Limiter
	onComment func(pageID, thread string)
}

func (s *Server) OnGuestComment(fn func(pageID, thread string)) { s.guest.onComment = fn }

func (s *Server) guestAllow(key string) bool {
	s.guest.once.Do(s.initGuestLimits)
	return s.guest.lim.Allow(key)
}

func (s *Server) guestLinkAllow(pageID string) bool {
	s.guest.once.Do(s.initGuestLimits)
	return s.guest.perLink.Allow(pageID)
}

func (s *Server) initGuestLimits() {
	s.guest.lim = ratelimit.New(guestLivePerMinute, time.Minute, s.now)
	s.guest.perLink = ratelimit.New(pages.GuestCommentsPerLinkHour, time.Hour, s.now)
}

type guestCommentBody struct {
	Name   string   `json:"name"`
	Text   string   `json:"text"`
	Parent string   `json:"parent"`
	Board  string   `json:"board"`
	X      *float64 `json:"x"`
	Y      *float64 `json:"y"`
}

func (s *Server) guestComments(w http.ResponseWriter, r *http.Request, rawTok string) {
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	ct, err := content.Verify(s.key, rawTok, s.now())
	if err != nil || !ct.Public || ct.Render || ct.Snapshot > 0 {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	p, err := s.pages.PublicGuestLive(r.Context(), ct.PageID, ct.LinkGen)
	if err != nil {
		if !errors.Is(err, pages.ErrNotFound) && !errors.Is(err, pages.ErrForbidden) && !errors.Is(err, pages.ErrLinkExpired) && !errors.As(err, new(*pages.LinkPendingError)) {
			log.Printf("live guest %s: %v", ct.PageID, err)
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "trang này không nhận bình luận của khách"})
		return
	}
	k, ok := s.kinds[p.LiveKind]
	if !ok || !slices.Contains(k.Private, "comments") {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": statusText[http.StatusNotFound]})
		return
	}
	if r.Method == http.MethodGet {
		s.listGuestComments(w, r, p.ID, k)
		return
	}
	if !s.guestAllow(ratelimit.ClientIP(r) + "|" + p.ID) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "bạn bình luận quá nhanh, hãy đợi một phút"})
		return
	}
	if !s.guestLinkAllow(p.ID) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "trang đang nhận quá nhiều bình luận của khách, hãy thử lại sau"})
		return
	}
	var body guestCommentBody
	if !decodeBody(w, r, maxPresenceBody, &body) {
		return
	}
	s.addGuestComment(w, r, p.ID, k, body)
}

func isGuest(d map[string]json.RawMessage) bool { return string(d["guest"]) == "1" }

func (s *Server) listGuestComments(w http.ResponseWriter, r *http.Request, pageID string, k Kind) {
	_, recs, err := s.store.Snapshot(r.Context(), pageID)
	if err == nil {
		recs, err = k.ShownOf(recs)
	}
	if err != nil {
		log.Printf("live guest list %s: %v", pageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	type item struct {
		ID   string          `json:"id"`
		Data json.RawMessage `json:"data"`
	}
	out := []item{}
	for _, rec := range recs {
		var d map[string]json.RawMessage
		if rec.Coll != "comments" || json.Unmarshal(rec.Data, &d) != nil || !isGuest(d) || string(d["gone"]) == "1" {
			continue
		}
		out = append(out, item{rec.ID, rec.Data})
	}
	writeJSON(w, http.StatusOK, map[string]any{"comments": out})
}

func newGuestID() (string, error) {
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "g" + hex.EncodeToString(b), nil
}

func guestOp(id string, body guestCommentBody, recs []Record) (Op, error) {
	data := map[string]any{"text": body.Text, "guest": 1}
	comments := map[string]map[string]json.RawMessage{}
	for _, rec := range recs {
		var d map[string]json.RawMessage
		if rec.Coll == "comments" && json.Unmarshal(rec.Data, &d) == nil {
			comments[rec.ID] = d
		}
	}
	guests := 0
	for _, d := range comments {
		if isGuest(d) {
			guests++
		}
	}
	if guests >= pages.MaxGuestCommentsPerPage {
		return Op{}, pages.ErrGuestLimit
	}
	if _, taken := comments[id]; taken {
		return Op{}, &RefusedError{IDs: []string{id}, Reason: "mã bình luận đã có"}
	}
	if body.Parent != "" {
		root, ok := comments[body.Parent]
		if !ok || !isGuest(root) || root["parent"] != nil || string(root["gone"]) == "1" {
			return Op{}, &RefusedError{IDs: []string{id}, Reason: "khách chỉ trả lời được chuỗi bình luận của khách"}
		}
		data["parent"] = body.Parent
		if b := root["board"]; b != nil {
			data["board"] = b
		}
	} else {
		if body.X == nil || body.Y == nil {
			return Op{}, &RefusedError{IDs: []string{id}, Reason: "thiếu vị trí ghim"}
		}
		data["x"], data["y"] = *body.X, *body.Y
		if body.Board != "" {
			data["board"] = body.Board
		}
	}
	raw, err := json.Marshal(data)
	return Op{Op: "set", Coll: "comments", ID: id, Data: raw}, err
}

func (s *Server) addGuestComment(w http.ResponseWriter, r *http.Request, pageID string, k Kind, body guestCommentBody) {
	name, text, err := pages.GuestText(body.Name, body.Text)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	body.Text = text
	id, err := newGuestID()
	if err == nil {
		err = s.seedCurrent(r.Context(), k, pageID)
	}
	if err == nil {
		_, err = s.edit(r.Context(), pageID, k, Author{Name: name, Guest: true}, 1, func(_ int64, recs []Record) ([]Op, error) {
			op, err := guestOp(id, body, recs)
			return []Op{op}, err
		})
	}
	var refused *RefusedError
	switch {
	case errors.Is(err, pages.ErrGuestLimit):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": err.Error()})
	case errors.As(err, &refused):
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": refused.Reason})
	case errors.Is(err, ErrLimit):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()})
	case err != nil:
		log.Printf("live guest comment %s: %v", pageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
	default:
		thread := body.Parent
		if thread == "" {
			thread = id
		}
		if s.guest.onComment != nil {
			s.guest.onComment(pageID, thread)
		}
		writeJSON(w, http.StatusCreated, map[string]string{"id": id})
	}
}
