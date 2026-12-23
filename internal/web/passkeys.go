package web

import (
	"errors"
	"log"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

const passkeysPath = "/settings/passkeys"

type passkeyHandlers struct{ pageHandlers }

func (h passkeyHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("POST /auth/passkey/begin", limitBody(formBodyLimit, http.HandlerFunc(h.beginSignIn)))
	mux.Handle("POST /auth/passkey/finish", limitBody(formBodyLimit, http.HandlerFunc(h.finishSignIn)))
	mux.Handle("GET "+passkeysPath, read(h.settings))
	mux.Handle("POST "+passkeysPath+"/begin", write(h.beginAdd))
	mux.Handle("POST "+passkeysPath, write(h.finishAdd))
	mux.Handle("POST "+passkeysPath+"/{pid}/delete", write(h.remove(false, passkeysPath)))
	mux.Handle("POST /admin/passkeys/{pid}/delete", write(h.adminOnly(h.remove(true, "/admin/whitelist"))))
}

func (h pageHandlers) loginData(r *http.Request, next, mobileChallenge string) viewData {
	lang := i18n.ForRequest(r, "")
	v := viewData{Worker: h.workerFor(auth.User{}), Lang: lang, Title: i18n.T(lang, "title.sign_in"), Logins: h.d.Logins, PasskeysOn: h.d.Passkeys != nil}
	if next = auth.SafeNext(next); next != "/" {
		v.Next = next
	}
	if auth.ValidChallenge(mobileChallenge) {
		v.MobileChallenge = mobileChallenge
	}
	return v
}

// login is public, so it gets no user or CSRF token.
func (h pageHandlers) login(w http.ResponseWriter, r *http.Request) {
	render(w, "login", "layout", http.StatusOK, h.loginData(r, r.URL.Query().Get("next"), ""))
}

// mobileLogin lets the person choose how to sign in when the app names no provider and there is a choice: several
// providers, or a passkey on this server. Otherwise, or with a named provider, the provider starts at once.
func (h pageHandlers) mobileLogin(start http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		provider, challenge := r.URL.Query().Get("provider"), r.URL.Query().Get("code_challenge")
		if h.d.Passkeys == nil || provider != "" && provider != "passkey" {
			start(w, r)
			return
		}
		if !auth.ValidChallenge(challenge) {
			http.Error(w, "invalid code_challenge", http.StatusBadRequest)
			return
		}
		if provider == "" && len(h.d.Logins) == 0 {
			used, err := h.d.Auth.AnyPasskey(r.Context())
			if err != nil {
				log.Printf("mobile sign-in: %v", err)
			} else if !used {
				start(w, r)
				return
			}
		}
		render(w, "login", "layout", http.StatusOK, h.loginData(r, "", challenge))
	}
}

func signInProblem(r *http.Request, err error) (int, string) {
	lang := i18n.ForRequest(r, "")
	switch {
	case errors.Is(err, auth.ErrPasskey):
		return http.StatusForbidden, i18n.T(lang, "login.passkey_refused")
	case errors.Is(err, auth.ErrPasskeyRate):
		return http.StatusTooManyRequests, i18n.T(lang, "login.passkey_too_many")
	}
	log.Printf("%s: %v", r.URL.Path, err)
	return http.StatusInternalServerError, i18n.T(lang, "error.internal")
}

func (h passkeyHandlers) beginSignIn(w http.ResponseWriter, r *http.Request) {
	if err := h.d.Passkeys.BeginSignIn(w, r); err != nil {
		status, msg := signInProblem(r, err)
		http.Error(w, msg, status)
	}
}

func (h passkeyHandlers) finishSignIn(w http.ResponseWriter, r *http.Request) {
	if err := h.d.Passkeys.FinishSignIn(w, r); err != nil {
		status, msg := signInProblem(r, err)
		v := h.loginData(r, r.PostFormValue("next"), r.PostFormValue("code_challenge"))
		v.Msg = msg
		render(w, "login", "layout", status, v)
	}
}

func (h passkeyHandlers) settings(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "passkeys.title")
	token, _ := auth.SessionTokenFrom(r.Context())
	var err error
	if v.Passkeys, err = h.d.Auth.Passkeys(r.Context(), v.User.ID); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.RecentSignIn, err = h.d.Auth.SignedInWithin(r.Context(), token, auth.RecentSignIn); err != nil {
		h.fail(w, r, err)
		return
	}
	render(w, "passkeys", "layout", http.StatusOK, v)
}

func (h passkeyHandlers) problem(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrStaleSignIn):
		v := h.data(r, "title.error")
		v.Status, v.Msg = http.StatusForbidden, i18n.T(reqLang(r), "passkeys.sign_in_again_text")
		if r.Header.Get("X-Requested-With") == "fetch" {
			http.Error(w, v.Msg, v.Status)
			return
		}
		render(w, "error", "layout", v.Status, v)
		return
	case errors.Is(err, auth.ErrPasskeyName):
		err = i18n.Wrap(pages.ErrInvalid, "tên passkey cần từ 1 đến 100 ký tự")
	case errors.Is(err, auth.ErrPasskeyLimit):
		err = i18n.Wrap(pages.ErrInvalid, "mỗi người có tối đa {0} passkey", auth.MaxPasskeys)
	case errors.Is(err, auth.ErrPasskey):
		err = i18n.Wrap(pages.ErrInvalid, "không thêm được passkey này, hãy thử lại")
	case errors.Is(err, auth.ErrNoPasskey), errors.Is(err, auth.ErrNotAllowed):
		err = pages.ErrNotFound
	}
	h.fail(w, r, err)
}

type passkeyRow struct {
	auth.Passkey
	CSRF string
}

func (d Deps) memberPasskeys(r *http.Request, csrf string) (map[string][]passkeyRow, error) {
	byEmail, err := d.Auth.PasskeysByEmail(r.Context())
	out := map[string][]passkeyRow{}
	for email, list := range byEmail {
		for _, k := range list {
			out[email] = append(out[email], passkeyRow{k, csrf})
		}
	}
	return out, err
}

func (h passkeyHandlers) beginAdd(w http.ResponseWriter, r *http.Request) {
	if err := h.d.Passkeys.BeginAdd(w, r); err != nil {
		h.problem(w, r, err)
	}
}

func (h passkeyHandlers) finishAdd(w http.ResponseWriter, r *http.Request) {
	if err := h.d.Passkeys.FinishAdd(w, r); err != nil {
		h.problem(w, r, err)
		return
	}
	http.Redirect(w, r, passkeysPath, http.StatusSeeOther)
}

func (h passkeyHandlers) remove(asAdmin bool, back string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		id, err := strconv.ParseInt(r.PathValue("pid"), 10, 64)
		if err != nil {
			h.fail(w, r, pages.ErrNotFound)
			return
		}
		if err := h.d.Passkeys.Remove(r.Context(), u, id, asAdmin); err != nil {
			h.problem(w, r, err)
			return
		}
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
}
