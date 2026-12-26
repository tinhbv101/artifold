package live

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"teampages/internal/content"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const (
	pollReadsPerSecond = 20
	pollVotesPerSecond = 5
	maxPollBody        = 32 << 10
)

// PollAsk is one request about the polls of a page. Page is the page that is open; Source, when set, another page whose blocks it shows.
type PollAsk struct {
	Page, Source string
	UID          int64
	// Public marks a reader of a public link or a thumbnail: nobody the poll could know.
	Public bool
	// Look marks a page shown inside another one, where nobody votes.
	Look bool
}

// PollAct is what a member does with one poll: vote for exactly Choices (none withdraws), or, as an editor, "held" (are there votes, and may
// Next stand beside them?) and "clear" (drop the votes of Round, and save Next when it is set, in one step). Poll is the poll as this person was
// shown it: a vote and a clear count only while it is still that one.
type PollAct struct {
	Source  string          `json:"source"`
	Block   string          `json:"block"`
	Act     string          `json:"act"`
	Choices []string        `json:"choices"`
	Poll    json.RawMessage `json:"poll"`
	Next    json.RawMessage `json:"next"`
	Round   string          `json:"round"`
}

// Polls answers _live/polls. A RefusedError reaches the reader with its text, pages.ErrNotFound and pages.ErrForbidden as no access.
type Polls interface {
	Read(ctx context.Context, ask PollAsk) (any, error)
	Act(ctx context.Context, ask PollAsk, act PollAct) (any, error)
}

// OnPolls sets who keeps the votes; call it before serving.
func (s *Server) OnPolls(p Polls) { s.polls = p }

// servePolls shows results and takes votes. It stands apart from ops: a vote is no change of the page, so a viewer may vote, on a locked page too.
func (s *Server) servePolls(w http.ResponseWriter, r *http.Request, rawTok string) {
	switch r.Method {
	case http.MethodGet, http.MethodPost:
	case http.MethodOptions:
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
		w.WriteHeader(http.StatusNoContent)
		return
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	pageID, uid, public, linkGen, ok := s.computeReader(rawTok)
	write := r.Method == http.MethodPost
	ct, err := content.Verify(s.key, rawTok, s.now())
	look := err == nil && ct.View
	if s.polls == nil || !ok || write && (public || look) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	reader, limit := "", pollReadsPerSecond
	if public {
		reader = ratelimit.ClientIP(r)
	}
	if write {
		reader, limit = "vote", pollVotesPerSecond
	}
	if !s.allow(rateKey{uid, "\x00polls|" + reader + "|" + pageID, false}, limit) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, uid, "thao tác quá nhanh, hãy thử lại")})
		return
	}
	if _, status := s.authorizeTitled(r.Context(), pageID, uid, public && uid == 0, linkGen); status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	ask := PollAsk{Page: pageID, Source: r.URL.Query().Get("source"), UID: uid, Public: public, Look: look}
	var out any
	if write {
		var act PollAct
		if !decodeBody(w, r, maxPollBody, &act) {
			return
		}
		ask.Source = act.Source
		out, err = s.polls.Act(r.Context(), ask, act)
	} else {
		out, err = s.polls.Read(r.Context(), ask)
	}
	var refused *RefusedError
	switch {
	case errors.As(err, &refused):
		s.sayRefused(w, r, uid, refused)
	case errors.Is(err, pages.ErrNotFound), errors.Is(err, pages.ErrForbidden):
		writeJSON(w, http.StatusForbidden, map[string]string{"error": s.say(r, uid, statusText[http.StatusForbidden])})
	case errors.Is(err, ErrRate):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, uid, "thao tác quá nhanh, hãy thử lại")})
	case errors.Is(err, ErrLimit):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": s.say(r, uid, err.Error())})
	case err != nil:
		log.Printf("live polls %s: %v", pageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
	default:
		writeJSON(w, http.StatusOK, out)
	}
}
