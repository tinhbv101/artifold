package live

import (
	"context"
	"log"
	"net/http"
	"sync"

	"teampages/internal/content"
)

// sessionRequests are the live requests under way, so that the end of a sign-in session cuts its streams.
type sessionRequests struct {
	alive func(ctx context.Context, id int64) (bool, error)
	mu    sync.Mutex
	open  map[*sessionRequest]struct{}
}

type sessionRequest struct {
	session int64
	cancel  context.CancelFunc
}

// SetSessions registers the check that a sign-in session still exists; set once before serving.
func (s *Server) SetSessions(alive func(ctx context.Context, id int64) (bool, error)) {
	s.sessions.alive = alive
}

// CloseEnded ends the live requests of every session that is gone.
func (s *Server) CloseEnded(ctx context.Context) {
	s.sessions.mu.Lock()
	open := make([]*sessionRequest, 0, len(s.sessions.open))
	for q := range s.sessions.open {
		open = append(open, q)
	}
	s.sessions.mu.Unlock()
	status := map[int64]int{}
	for _, q := range open {
		if _, asked := status[q.session]; !asked {
			status[q.session] = s.sessionStatus(ctx, q.session)
		}
		if status[q.session] != 0 {
			q.cancel()
		}
	}
}

func (s *Server) sessionStatus(ctx context.Context, id int64) int {
	alive, err := s.sessions.alive(ctx, id)
	switch {
	case err != nil:
		log.Printf("live session: %v", err)
		return http.StatusInternalServerError
	case !alive:
		return http.StatusForbidden
	}
	return 0
}

// inSession ties r to the session its token was signed in; status is not 0 when that session is gone. Tokens without a
// session pass: public links, API keys, renders, and tokens signed before they carried one. release must be called.
func (s *Server) inSession(r *http.Request, rawTok string) (_ *http.Request, release func(), status int) {
	var id int64
	if lt, err := content.VerifyLive(s.key, rawTok, s.now()); err == nil {
		id = lt.Session
	} else if ct, err := content.Verify(s.key, rawTok, s.now()); err == nil {
		id = ct.Session
	}
	if id == 0 || s.sessions.alive == nil {
		return r, func() {}, 0
	}
	ctx, cancel := context.WithCancel(r.Context())
	q := &sessionRequest{session: id, cancel: cancel}
	s.sessions.mu.Lock()
	s.sessions.open[q] = struct{}{}
	s.sessions.mu.Unlock()
	release = func() {
		cancel()
		s.sessions.mu.Lock()
		defer s.sessions.mu.Unlock()
		delete(s.sessions.open, q)
	}
	return r.WithContext(ctx), release, s.sessionStatus(ctx, id)
}
