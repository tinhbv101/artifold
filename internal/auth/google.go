package auth

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"teampages/internal/config"
)

const oauthCookie = "__Host-tp_oauth"

// ErrNotAllowed means the Google account may not sign in (unverified or not whitelisted).
var ErrNotAllowed = errors.New("not authorized")

type Google struct {
	cfg        config.Config
	store      *Store
	sessionTTL time.Duration

	mu       sync.Mutex
	provider *oidc.Provider
}

// NewGoogle does no network I/O; OIDC discovery happens on first use and is retried until it succeeds.
func NewGoogle(cfg config.Config, store *Store) (*Google, error) {
	if cfg.GoogleClientID == "" || cfg.GoogleClientSecret == "" || cfg.AppOrigin == "" {
		return nil, errors.New("google: client id, secret and app origin are required")
	}
	return &Google{cfg: cfg, store: store, sessionTTL: cfg.SessionTTL}, nil
}

func (g *Google) oauth(ctx context.Context) (*oauth2.Config, *oidc.Provider, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.provider == nil {
		p, err := oidc.NewProvider(ctx, "https://accounts.google.com")
		if err != nil {
			return nil, nil, fmt.Errorf("oidc discovery: %w", err)
		}
		g.provider = p
	}
	return &oauth2.Config{
		ClientID:     g.cfg.GoogleClientID,
		ClientSecret: g.cfg.GoogleClientSecret,
		Endpoint:     g.provider.Endpoint(),
		RedirectURL:  g.cfg.AppOrigin + "/auth/callback",
		Scopes:       []string{oidc.ScopeOpenID, "email", "profile"},
	}, g.provider, nil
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

// Start handles GET /auth/google?next=<path>.
func (g *Google) Start(w http.ResponseWriter, r *http.Request) {
	g.start(w, r, SafeNext(r.URL.Query().Get("next")))
}

// MobileStart handles GET /auth/mobile/start?code_challenge=<S256 base64url>.
func (g *Google) MobileStart(w http.ResponseWriter, r *http.Request) {
	ch := r.URL.Query().Get("code_challenge")
	if !ValidChallenge(ch) {
		http.Error(w, "invalid code_challenge", http.StatusBadRequest)
		return
	}
	g.start(w, r, mobileNext+ch)
}

func (g *Google) start(w http.ResponseWriter, r *http.Request, next string) {
	oc, _, err := g.oauth(r.Context())
	if err != nil {
		log.Printf("google start: %v", err)
		http.Error(w, "login unavailable", http.StatusBadGateway)
		return
	}
	state, err1 := randomString()
	nonce, err2 := randomString()
	if err := errors.Join(err1, err2); err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	verifier := oauth2.GenerateVerifier()
	opts := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if strings.HasPrefix(next, mobileNext) {
		// The account chooser shows which account the app is about to get.
		opts = append(opts, oauth2.SetAuthURLParam("prompt", "select_account"))
	}
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Value: packOAuth(state, nonce, verifier, next), Path: "/",
		MaxAge: 600, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, oc.AuthCodeURL(state, opts...), http.StatusFound)
}

// Callback handles GET /auth/callback.
func (g *Google) Callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(oauthCookie)
	http.SetCookie(w, &http.Cookie{Name: oauthCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	if err != nil {
		http.Error(w, "login expired, try again", http.StatusBadRequest)
		return
	}
	state, nonce, verifier, next, ok := unpackOAuth(c.Value)
	if !ok || subtle.ConstantTimeCompare([]byte(state), []byte(r.URL.Query().Get("state"))) != 1 {
		http.Error(w, "invalid login state", http.StatusBadRequest)
		return
	}
	code := r.URL.Query().Get("code")
	if code == "" {
		http.Error(w, "login cancelled", http.StatusBadRequest)
		return
	}

	ctx := r.Context()
	oc, p, err := g.oauth(ctx)
	if err != nil {
		log.Printf("google callback: %v", err)
		http.Error(w, "login unavailable", http.StatusBadGateway)
		return
	}
	tok, err := oc.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		log.Printf("google exchange: %v", err)
		http.Error(w, "login failed", http.StatusBadRequest)
		return
	}
	raw, _ := tok.Extra("id_token").(string)
	idt, err := p.Verifier(&oidc.Config{ClientID: g.cfg.GoogleClientID}).Verify(ctx, raw)
	if err != nil || subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(nonce)) != 1 {
		http.Error(w, "invalid id token", http.StatusBadRequest)
		return
	}
	var claims struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := idt.Claims(&claims); err != nil {
		http.Error(w, "invalid id token", http.StatusBadRequest)
		return
	}

	u, err := g.handleClaims(ctx, claims.Email, claims.EmailVerified, claims.Name, claims.Picture)
	if errors.Is(err, ErrNotAllowed) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `<!DOCTYPE html><title>Not authorized</title><h1>Not authorized</h1><p>This Google account is not allowed to use Artifold. Ask an admin to add it.</p>`)
		return
	}
	if err != nil {
		log.Printf("google login: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	g.finish(w, r, u, next)
}

// finish signs the browser in, or for a mobile sign-in hands the app a one-time code instead.
func (g *Google) finish(w http.ResponseWriter, r *http.Request, u User, next string) {
	if challenge, ok := strings.CutPrefix(next, mobileNext); ok {
		code, err := g.store.CreateMobileCode(r.Context(), u.ID, challenge)
		if err != nil {
			log.Printf("mobile code: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, mobileRedirect+"?code="+url.QueryEscape(code), http.StatusFound)
		return
	}
	session, err := g.store.CreateSession(r.Context(), u.ID)
	if err != nil {
		log.Printf("google login: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	SetSessionCookie(w, session, g.sessionTTL)
	http.Redirect(w, r, SafeNext(next), http.StatusFound)
}

// handleClaims turns verified ID token claims into a user; the whitelist is checked before any user row is written.
func (g *Google) handleClaims(ctx context.Context, email string, verified bool, name, picture string) (User, error) {
	if !verified {
		return User{}, fmt.Errorf("%w: email not verified", ErrNotAllowed)
	}
	ok, err := g.store.IsAllowed(ctx, email)
	if err != nil {
		return User{}, err
	}
	if !ok {
		return User{}, ErrNotAllowed
	}
	return g.store.UpsertUser(ctx, email, name, picture)
}
