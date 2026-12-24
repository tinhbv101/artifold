package auth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Identity is what a provider vouches for after sign-in.
type Identity struct {
	Email         string
	EmailVerified bool
	Name, Picture string
}

// Flow is one sign-in provider's browser and mobile OAuth flow: state, PKCE and, for OIDC, a nonce.
type Flow struct {
	Name, Label string
	store       *Store
	sessionTTL  time.Duration
	cookie      string
	config      func(ctx context.Context) (*oauth2.Config, error)
	identify    func(ctx context.Context, oc *oauth2.Config, tok *oauth2.Token, nonce string) (Identity, error)
	nonce       bool
	mobileOpts  []oauth2.AuthCodeOption
	domains     []string
}

// Start handles GET /auth/{provider}?next=<path>.
func (f *Flow) Start(w http.ResponseWriter, r *http.Request) {
	f.start(w, r, SafeNext(r.URL.Query().Get("next")))
}

// MobileStart handles a mobile sign-in start with ?code_challenge=<S256 base64url>.
func (f *Flow) MobileStart(w http.ResponseWriter, r *http.Request) {
	ch := r.URL.Query().Get("code_challenge")
	if !ValidChallenge(ch) {
		http.Error(w, "invalid code_challenge", http.StatusBadRequest)
		return
	}
	f.start(w, r, mobileNext+ch)
}

func (f *Flow) clearCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: f.cookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (f *Flow) start(w http.ResponseWriter, r *http.Request, next string) {
	oc, err := f.config(r.Context())
	if err != nil {
		log.Printf("%s start: %v", f.Name, err)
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
	opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(verifier)}
	if f.nonce {
		opts = append(opts, oidc.Nonce(nonce))
	}
	if strings.HasPrefix(next, mobileNext) {
		opts = append(opts, f.mobileOpts...)
	}
	http.SetCookie(w, &http.Cookie{Name: f.cookie, Value: packOAuth(state, nonce, verifier, next), Path: "/",
		MaxAge: 600, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, oc.AuthCodeURL(state, opts...), http.StatusFound)
}

// Callback handles the provider's redirect back with code and state.
func (f *Flow) Callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(f.cookie)
	f.clearCookie(w)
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
	oc, err := f.config(ctx)
	if err != nil {
		log.Printf("%s callback: %v", f.Name, err)
		http.Error(w, "login unavailable", http.StatusBadGateway)
		return
	}
	tok, err := oc.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		log.Printf("%s exchange: %v", f.Name, err)
		http.Error(w, "login failed", http.StatusBadRequest)
		return
	}
	id, err := f.identify(ctx, oc, tok, nonce)
	if err != nil {
		log.Printf("%s identity: %v", f.Name, err)
		http.Error(w, "invalid id token", http.StatusBadRequest)
		return
	}
	u, err := f.handleClaims(ctx, id.Email, id.EmailVerified, id.Name, id.Picture)
	if errors.Is(err, ErrNotAllowed) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `<!DOCTYPE html><title>Not authorized</title><h1>Not authorized</h1><p>This account is not allowed to use Artifold. Ask an admin to add it, or ask a page owner to invite this email.</p>`)
		return
	}
	if err != nil {
		log.Printf("%s login: %v", f.Name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	f.finish(w, r, u, next)
}

// finish signs the browser in, or for a mobile sign-in asks the person to confirm before the app gets a code.
func (f *Flow) finish(w http.ResponseWriter, r *http.Request, u User, next string) {
	f.finishWith(w, r, u, 0, next)
}

func (f *Flow) finishWith(w http.ResponseWriter, r *http.Request, u User, passkeyID int64, next string) {
	challenge, app := strings.CutPrefix(next, mobileNext)
	from, err := recogniseDevice(w, r, f.Name, app)
	if err != nil {
		log.Printf("%s login: %v", f.Name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if app {
		f.askMobileConfirm(w, u, passkeyID, challenge, from)
		return
	}
	session, err := f.store.createSession(r.Context(), u.ID, passkeyID, from)
	if err != nil {
		log.Printf("%s login: %v", f.Name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	SetSessionCookie(w, session, f.sessionTTL)
	http.Redirect(w, r, SafeNext(next), http.StatusFound)
}

func (f *Flow) domainAllowed(email string) bool {
	_, domain, _ := strings.Cut(NormalizeEmail(email), "@")
	return len(f.domains) == 0 || slices.Contains(f.domains, domain)
}

// handleClaims turns a provider's verified email into a user; the whitelist and guest invites are checked before any
// user row is written.
func (f *Flow) handleClaims(ctx context.Context, email string, verified bool, name, picture string) (User, error) {
	if !verified || NormalizeEmail(email) == "" {
		return User{}, fmt.Errorf("%w: email not verified", ErrNotAllowed)
	}
	if !f.domainAllowed(email) {
		return User{}, fmt.Errorf("%w: email domain not allowed for %s", ErrNotAllowed, f.Name)
	}
	member, guest, err := f.store.Admit(ctx, email)
	if err != nil {
		return User{}, err
	}
	if !member && !guest {
		return User{}, ErrNotAllowed
	}
	u, err := f.store.UpsertUser(ctx, email, name, picture)
	u.External = guest
	return u, err
}

type oidcSource struct {
	issuer, clientID, secret, redirectURL string
	scopes                                []string
	discoveredIssuer                      string
	claims                                func(idt *oidc.IDToken) (Identity, error)

	mu       sync.Mutex
	provider *oidc.Provider
}

func (o *oidcSource) config(ctx context.Context) (*oauth2.Config, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.provider == nil {
		dctx := ctx
		if o.discoveredIssuer != "" {
			dctx = oidc.InsecureIssuerURLContext(ctx, o.discoveredIssuer)
		}
		p, err := oidc.NewProvider(dctx, o.issuer)
		if err != nil {
			return nil, fmt.Errorf("oidc discovery: %w", err)
		}
		o.provider = p
	}
	return &oauth2.Config{ClientID: o.clientID, ClientSecret: o.secret, Endpoint: o.provider.Endpoint(),
		RedirectURL: o.redirectURL, Scopes: append([]string{oidc.ScopeOpenID, "email", "profile"}, o.scopes...)}, nil
}

func (o *oidcSource) identify(ctx context.Context, _ *oauth2.Config, tok *oauth2.Token, nonce string) (Identity, error) {
	raw, _ := tok.Extra("id_token").(string)
	o.mu.Lock()
	p := o.provider
	o.mu.Unlock()
	idt, err := p.Verifier(&oidc.Config{ClientID: o.clientID, SkipIssuerCheck: o.discoveredIssuer != ""}).Verify(ctx, raw)
	if err != nil {
		return Identity{}, err
	}
	if subtle.ConstantTimeCompare([]byte(idt.Nonce), []byte(nonce)) != 1 {
		return Identity{}, errors.New("nonce mismatch")
	}
	return o.claims(idt)
}

func verifiedEmailClaims(idt *oidc.IDToken) (Identity, error) {
	var c struct {
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
		Name          string `json:"name"`
		Picture       string `json:"picture"`
	}
	if err := idt.Claims(&c); err != nil {
		return Identity{}, err
	}
	return Identity{Email: c.Email, EmailVerified: c.EmailVerified, Name: c.Name, Picture: c.Picture}, nil
}
