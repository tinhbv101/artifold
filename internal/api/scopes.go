package api

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"teampages/internal/apikey"
	"teampages/internal/auth"
)

const keyTokenPrefix = "tp_"

// keyAuth serves next as the owner of an API key whose scope allows the request; it writes nothing and
// returns false when key is not a valid key, so a session token that happens to look like one still works.
func (a api) keyAuth(w http.ResponseWriter, r *http.Request, key string, next http.Handler) bool {
	u, scope, err := a.d.Keys.Lookup(r.Context(), key)
	if errors.Is(err, apikey.ErrInvalidKey) || err == nil && u.External {
		return false
	}
	if err != nil {
		log.Printf("api key lookup: %v", err)
		writeError(w, http.StatusInternalServerError, "internal error")
		return true
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/"+accessRoot) || strings.HasPrefix(r.URL.Path, "/api/v1/"+readRoot) {
		writeError(w, http.StatusNotFound, "not found")
		return true
	}
	if !scopeAllows(scope, r) {
		writeError(w, http.StatusForbidden, "this API key's scope does not allow this request")
		return true
	}
	next.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), u, "")))
	return true
}

// sessionOnly are requests no API key may make: they manage keys or the team, or hand out something that keeps working
// after the key is revoked.
func sessionOnly(r *http.Request) bool {
	p := strings.TrimPrefix(r.URL.Path, "/api/v1/")
	switch top, _, _ := strings.Cut(p, "/"); top {
	case "keys", "admin", "sessions", accessRoot, readRoot:
		return true
	case "push":
		return r.Method == http.MethodPost
	case "calendar":
		return p == "calendar/rotate"
	case "webhooks":
		return r.Method == http.MethodPost && !strings.HasSuffix(p, "/resume")
	}
	return false
}

func scopeAllows(scope string, r *http.Request) bool {
	if sessionOnly(r) {
		return false
	}
	p := r.URL.Path
	switch scope {
	case apikey.ScopeFull:
		return true
	case apikey.ScopeRead:
		return r.Method == http.MethodGet || r.Method == http.MethodHead
	case apikey.ScopeClips:
		return p == "/api/v1/clips" || strings.HasPrefix(p, "/api/v1/clips/")
	}
	return false
}
