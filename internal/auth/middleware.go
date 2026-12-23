package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"
)

const SessionCookie = "__Host-tp_session"

type userKey struct{}
type tokenKey struct{}

func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(userKey{}).(User)
	return u, ok
}

// WithUser stores the signed-in user and raw session token, as RequireUser does.
func WithUser(ctx context.Context, u User, token string) context.Context {
	return context.WithValue(context.WithValue(ctx, userKey{}, u), tokenKey{}, token)
}

func SessionTokenFrom(ctx context.Context) (string, bool) {
	t, ok := ctx.Value(tokenKey{}).(string)
	return t, ok
}

func SetSessionCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: token, Path: "/", MaxAge: int(ttl.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func ClearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

// LoginURL is the login page that returns to next after sign-in.
func LoginURL(next string) string {
	if next = SafeNext(next); next == "/" {
		return "/login"
	}
	return "/login?next=" + url.QueryEscape(next)
}

// htmxPage is the page an htmx request came from; r.URL is only the fragment endpoint.
func htmxPage(r *http.Request) string {
	u, err := url.Parse(r.Header.Get("HX-Current-URL"))
	if err != nil {
		return "/"
	}
	return u.RequestURI()
}

// RequireUser puts the session's user and raw token in the context. Without a session, htmx and fetch
// requests get 401 (htmx also HX-Redirect), other GETs go to /login and the rest get 401.
func RequireUser(store *Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			c, err := r.Cookie(SessionCookie)
			var u User
			if err == nil {
				u, err = store.SessionUser(r.Context(), c.Value)
			}
			switch {
			case err == nil:
				next.ServeHTTP(w, r.WithContext(WithUser(r.Context(), u, c.Value)))
			case errors.Is(err, http.ErrNoCookie) || errors.Is(err, ErrNoSession):
				if r.Header.Get("HX-Request") == "true" {
					w.Header().Set("HX-Redirect", LoginURL(htmxPage(r)))
				}
				if r.Header.Get("HX-Request") == "true" || r.Header.Get("X-Requested-With") == "fetch" {
					http.Error(w, "unauthorized", http.StatusUnauthorized)
					return
				}
				if r.Method == http.MethodGet || r.Method == http.MethodHead {
					http.Redirect(w, r, LoginURL(r.URL.RequestURI()), http.StatusFound)
					return
				}
				http.Error(w, "unauthorized", http.StatusUnauthorized)
			default:
				log.Printf("session lookup: %v", err)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		})
	}
}

// CSRFToken is an HMAC of the session token; the prefix keeps it apart from other uses of the key.
func CSRFToken(key []byte, sessionToken string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("csrf:" + sessionToken))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func sameOrigin(r *http.Request, appOrigin string) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "same-origin" || (site == "" && r.Header.Get("Origin") == appOrigin)
}

// CheckWrite guards non-GET/HEAD requests; it must run after RequireUser.
func CheckWrite(key []byte, appOrigin string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				next.ServeHTTP(w, r)
				return
			}
			ours := sameOrigin(r, appOrigin)
			sess, ok := SessionTokenFrom(r.Context())
			got := r.Header.Get("X-CSRF-Token")
			if got == "" && ours && ok {
				got = r.PostFormValue("csrf")
			}
			if !ours || !ok || !hmac.Equal([]byte(got), []byte(CSRFToken(key, sess))) {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
