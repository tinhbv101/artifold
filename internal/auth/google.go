package auth

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"unicode"

	"golang.org/x/oauth2"

	"teampages/internal/config"
)

const oauthCookie = "__Host-tp_oauth"

// ErrNotAllowed means the account may not sign in (unverified email, or neither whitelisted nor invited).
var ErrNotAllowed = errors.New("not authorized")

type Google struct {
	*Flow
	src *oidcSource
}

// NewGoogle does no network I/O; OIDC discovery happens on first use and is retried until it succeeds.
func NewGoogle(cfg config.Config, store *Store) (*Google, error) {
	if cfg.GoogleClientID == "" || cfg.GoogleClientSecret == "" || cfg.AppOrigin == "" {
		return nil, errors.New("google: client id, secret and app origin are required")
	}
	src := &oidcSource{issuer: "https://accounts.google.com", clientID: cfg.GoogleClientID, secret: cfg.GoogleClientSecret,
		redirectURL: cfg.AppOrigin + "/auth/callback", claims: verifiedEmailClaims}
	f := &Flow{Name: "google", Label: "Google", store: store, sessionTTL: cfg.SessionTTL, cookie: oauthCookie,
		config: src.config, identify: src.identify, nonce: true, domains: cfg.GoogleAllowedDomains,
		mobileOpts: []oauth2.AuthCodeOption{oauth2.SetAuthURLParam("prompt", "select_account")}}
	return &Google{Flow: f, src: src}, nil
}

func randomString() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

const maxNextLen = 2048

// SafeNext returns s if it is a same-site path, otherwise "/".
func SafeNext(s string) string {
	if len(s) > maxNextLen || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") ||
		// Browsers read '\' as '/', and http.Redirect's path.Clean can surface it as "/\host".
		strings.Contains(s, `\`) ||
		strings.ContainsFunc(s, unicode.IsControl) {
		return "/"
	}
	return s
}

// packOAuth base64-encodes next because cookie values may not hold ';', spaces or quotes.
func packOAuth(state, nonce, verifier, next string) string {
	return state + "." + nonce + "." + verifier + "." + base64.RawURLEncoding.EncodeToString([]byte(next))
}

func unpackOAuth(v string) (state, nonce, verifier, next string, ok bool) {
	parts := strings.Split(v, ".")
	if len(parts) != 4 {
		return "", "", "", "", false
	}
	n, err := base64.RawURLEncoding.DecodeString(parts[3])
	if err != nil {
		return "", "", "", "", false
	}
	return parts[0], parts[1], parts[2], string(n), true
}

// mobileNext marks a mobile sign-in in the OAuth cookie's next field; SafeNext never yields it.
const mobileNext = "mobile:"

// mobileRedirect is fixed: clients never supply a redirect URI.
const mobileRedirect = "artifold://auth"
