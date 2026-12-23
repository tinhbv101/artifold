package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"

	"teampages/internal/config"
	"teampages/internal/ratelimit"
)

const (
	// RecentSignIn is how old a session may be when a passkey is added.
	RecentSignIn = 10 * time.Minute
	// MaxPasskeys is how many passkeys one person can keep.
	MaxPasskeys = 20

	passkeyCookie     = "__Host-tp_passkey"
	passkeyTTL        = 5 * time.Minute
	passkeysPerMinute = 60
	maxPasskeyName    = 100

	ceremonySignIn = "sign-in"
	ceremonyAdd    = "add"
)

var (
	// ErrPasskey is the only answer to a refused passkey; the server log has the reason.
	ErrPasskey       = errors.New("passkey not accepted")
	ErrPasskeyRate   = errors.New("too many passkey attempts")
	ErrPasskeyName   = errors.New("invalid passkey name")
	ErrPasskeyLimit  = errors.New("too many passkeys")
	ErrStaleSignIn   = errors.New("sign in again first")
	ErrNoPasskey     = errors.New("no such passkey")
	errPasskeyCloned = errors.New("sign counter went backwards, the passkey may be cloned")
)

// Passkeys runs the WebAuthn ceremonies. A started ceremony lives only in a signed cookie of the browser that asked
// for it, so starting one stores nothing; a completed one is remembered until it would have expired.
type Passkeys struct {
	wa     *webauthn.WebAuthn
	store  *Store
	flow   *Flow
	key    []byte
	origin string
	perIP  *ratelimit.Limiter
	onAdd,
	onRemove,
	onClone func(ctx context.Context, userID int64, name string)
}

// NewPasskeys takes the RP id and origin from the app origin; it fails when that host is an IP address, which WebAuthn
// does not allow. It does no network I/O.
func NewPasskeys(cfg config.Config, store *Store) (*Passkeys, error) {
	u, err := url.Parse(cfg.AppOrigin)
	if err != nil {
		return nil, err
	}
	timeout := webauthn.TimeoutConfig{Enforce: true, Timeout: passkeyTTL, TimeoutUVD: passkeyTTL}
	wa, err := webauthn.New(&webauthn.Config{
		RPID: strings.ToLower(u.Hostname()), RPDisplayName: "Artifold", RPOrigins: []string{cfg.AppOrigin},
		AttestationPreference: protocol.PreferNoAttestation,
		AuthenticatorSelection: protocol.AuthenticatorSelection{RequireResidentKey: protocol.ResidentKeyRequired(),
			ResidentKey: protocol.ResidentKeyRequirementRequired, UserVerification: protocol.VerificationRequired},
		Timeouts: webauthn.TimeoutsConfig{Login: timeout, Registration: timeout},
	})
	if err != nil {
		return nil, err
	}
	return &Passkeys{wa: wa, store: store, key: cfg.SigningKey, origin: cfg.AppOrigin,
		flow:  &Flow{Name: "passkey", store: store, sessionTTL: cfg.SessionTTL},
		perIP: ratelimit.New(passkeysPerMinute, time.Minute, time.Now)}, nil
}

// OnAdd registers fn to run after a passkey is added; set once before serving.
func (p *Passkeys) OnAdd(fn func(ctx context.Context, userID int64, name string)) { p.onAdd = fn }

// OnRemove registers fn to run after someone's passkey is removed, by them or by an administrator; set once before serving.
func (p *Passkeys) OnRemove(fn func(ctx context.Context, userID int64, name string)) { p.onRemove = fn }

// OnClone registers fn to run after a sign-in is refused because the passkey may be cloned; set once before serving.
func (p *Passkeys) OnClone(fn func(ctx context.Context, userID int64, name string)) { p.onClone = fn }

// Remove deletes actor's own passkey, or with asAdmin anyone's, and ends every session it opened; a missing one is
// ErrNoPasskey.
func (p *Passkeys) Remove(ctx context.Context, actor User, id int64, asAdmin bool) error {
	owner, name, err := p.store.removePasskey(ctx, actor, id, asAdmin)
	if err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	if p.onRemove != nil {
		p.onRemove(ctx, owner, name)
	}
	u, err := p.store.UserByID(ctx, owner)
	p.store.audit(ctx, actor.ID, "passkey_remove", map[string]any{"name": name, "email": u.Email})
	return err
}

type ceremony struct {
	Kind    string               `json:"kind"`
	Session string               `json:"session,omitempty"`
	Data    webauthn.SessionData `json:"data"`
	next    string
}

func (p *Passkeys) mac(payload string) string {
	m := hmac.New(sha256.New, p.key)
	m.Write([]byte("passkey:" + payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (p *Passkeys) issue(w http.ResponseWriter, c ceremony, options any) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	body, err := json.Marshal(options)
	if err != nil {
		return err
	}
	payload := base64.RawURLEncoding.EncodeToString(b) + "." + base64.RawURLEncoding.EncodeToString([]byte(c.next))
	http.SetCookie(w, &http.Cookie{Name: passkeyCookie, Value: payload + "." + p.mac(payload), Path: "/",
		MaxAge: int(passkeyTTL.Seconds()), Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if _, err := w.Write(body); err != nil {
		log.Printf("passkey options: %v", err)
	}
	return nil
}

func (p *Passkeys) resume(w http.ResponseWriter, r *http.Request, kind string) (ceremony, error) {
	http.SetCookie(w, &http.Cookie{Name: passkeyCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	cookie, err := r.Cookie(passkeyCookie)
	if err != nil {
		return ceremony{}, err
	}
	parts := strings.Split(cookie.Value, ".")
	if len(parts) != 3 || !hmac.Equal([]byte(parts[2]), []byte(p.mac(parts[0]+"."+parts[1]))) {
		return ceremony{}, errors.New("cookie is not ours")
	}
	b, err1 := base64.RawURLEncoding.DecodeString(parts[0])
	next, err2 := base64.RawURLEncoding.DecodeString(parts[1])
	if err := errors.Join(err1, err2); err != nil {
		return ceremony{}, err
	}
	c := ceremony{next: string(next)}
	if err := json.Unmarshal(b, &c); err != nil {
		return ceremony{}, err
	}
	if c.Kind != kind {
		return ceremony{}, fmt.Errorf("cookie is for %q", c.Kind)
	}
	return c, nil
}

func (p *Passkeys) admit(r *http.Request) error {
	if !sameOrigin(r, p.origin) {
		return ErrPasskey
	}
	if !p.perIP.Allow(ratelimit.ClientIP(r)) {
		return ErrPasskeyRate
	}
	return nil
}

// BeginSignIn answers with sign-in options for any passkey, so it says nothing about who has one. The form carries
// where to go next, or the app's code_challenge for a mobile sign-in.
func (p *Passkeys) BeginSignIn(w http.ResponseWriter, r *http.Request) error {
	if err := p.admit(r); err != nil {
		return err
	}
	next := SafeNext(r.PostFormValue("next"))
	if challenge := r.PostFormValue("code_challenge"); challenge != "" {
		if !ValidChallenge(challenge) {
			return ErrPasskey
		}
		next = mobileNext + challenge
	}
	options, data, err := p.wa.BeginDiscoverableLogin()
	if err != nil {
		return err
	}
	return p.issue(w, ceremony{Kind: ceremonySignIn, Data: *data, next: next}, options)
}

// FinishSignIn checks the posted credential and then signs in exactly as the other providers do. On an error it has
// written no body.
func (p *Passkeys) FinishSignIn(w http.ResponseWriter, r *http.Request) error {
	if err := p.admit(r); err != nil {
		return err
	}
	c, err := p.resume(w, r, ceremonySignIn)
	if err != nil {
		return refuse("sign-in", err)
	}
	u, passkeyID, err := p.verifySignIn(r.Context(), c, r.PostFormValue("credential"))
	if err != nil {
		return refuse("sign-in", err)
	}
	w.Header().Set("Cache-Control", "no-store")
	p.flow.finishWith(w, r, u, passkeyID, c.next)
	return nil
}

func refuse(what string, err error) error {
	var detail *protocol.Error
	if errors.As(err, &detail) {
		log.Printf("passkey %s refused: %q %q", what, detail.Details, detail.DevInfo)
	} else {
		log.Printf("passkey %s refused: %q", what, err.Error())
	}
	return ErrPasskey
}

func (p *Passkeys) verifySignIn(ctx context.Context, c ceremony, credential string) (User, int64, error) {
	parsed, err := protocol.ParseCredentialRequestResponseBytes([]byte(credential))
	if err != nil {
		return User{}, 0, err
	}
	var key storedPasskey
	_, checked, err := p.wa.ValidatePasskeyLogin(func(id, handle []byte) (webauthn.User, error) {
		var err error
		key, err = p.store.passkeyByID(ctx, id, handle)
		return key.owner, err
	}, c.Data, parsed)
	if err != nil {
		return User{}, 0, err
	}
	err = p.store.usePasskey(ctx, key, checked, c.Data)
	ctx = context.WithoutCancel(ctx)
	if err != nil {
		if errors.Is(err, errPasskeyCloned) {
			p.store.audit(ctx, key.owner.ID, "passkey_clone", map[string]any{"name": key.Name})
			if p.onClone != nil {
				p.onClone(ctx, key.owner.ID, key.Name)
			}
		}
		return User{}, 0, err
	}
	u, err := p.store.UserByID(ctx, key.owner.ID)
	if err != nil {
		return User{}, 0, err
	}
	p.store.audit(ctx, u.ID, "passkey_login", map[string]any{"name": key.Name})
	return u, key.ID, nil
}

// BeginAdd answers with registration options for the signed-in member; it must run after RequireUser and CheckWrite.
func (p *Passkeys) BeginAdd(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	u, _ := UserFrom(ctx)
	token, _ := SessionTokenFrom(ctx)
	if u.External {
		return ErrNotAllowed
	}
	recent, err := p.store.SignedInWithin(ctx, token, RecentSignIn)
	if err != nil {
		return err
	}
	if !recent {
		return ErrStaleSignIn
	}
	owner, err := p.store.passkeyOwner(ctx, u)
	if err != nil {
		return err
	}
	if len(owner.credentials) >= MaxPasskeys {
		return ErrPasskeyLimit
	}
	options, data, err := p.wa.BeginRegistration(owner, webauthn.WithExclusions(webauthn.Credentials(owner.credentials).CredentialDescriptors()))
	if err != nil {
		return err
	}
	return p.issue(w, ceremony{Kind: ceremonyAdd, Session: hashToken(token), Data: *data}, options)
}

// FinishAdd stores the posted credential under the posted name; it must run after RequireUser and CheckWrite.
func (p *Passkeys) FinishAdd(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	u, _ := UserFrom(ctx)
	token, _ := SessionTokenFrom(ctx)
	c, err := p.resume(w, r, ceremonyAdd)
	if err != nil {
		return refuse("add", err)
	}
	name := strings.TrimSpace(r.PostFormValue("name"))
	if name == "" || utf8.RuneCountInString(name) > maxPasskeyName {
		return ErrPasskeyName
	}
	if !hmac.Equal([]byte(c.Session), []byte(hashToken(token))) {
		return refuse("add", errors.New("ceremony of another session"))
	}
	parsed, err := protocol.ParseCredentialCreationResponseBytes([]byte(r.PostFormValue("credential")))
	if err != nil {
		return refuse("add", err)
	}
	owner, err := p.store.passkeyOwner(ctx, u)
	if err != nil {
		return err
	}
	credential, err := p.wa.CreateCredential(owner, c.Data, parsed)
	if err != nil {
		return refuse("add", err)
	}
	recent, err := p.store.SignedInWithin(ctx, token, RecentSignIn)
	if err != nil {
		return err
	}
	if !recent {
		return ErrStaleSignIn
	}
	if err := p.store.addPasskey(ctx, u.ID, token, name, credential, c.Data); err != nil {
		return refuse("add", err)
	}
	ctx = context.WithoutCancel(ctx)
	p.store.audit(ctx, u.ID, "passkey_add", map[string]any{"name": name})
	if p.onAdd != nil {
		p.onAdd(ctx, u.ID, name)
	}
	return nil
}
