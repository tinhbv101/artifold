package auth

import (
	"crypto/subtle"
	"html/template"
	"log"
	"maps"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const (
	mobilePendingCookie = "__Host-tp_mobile"
	mobilePendingTTL    = 5 * time.Minute
)

type mobilePending struct {
	userID    int64
	passkeyID int64
	email     string
	challenge string
	token     string
	expires   time.Time
	from      signIn
}

type mobilePendings struct {
	mu   sync.Mutex
	byID map[string]mobilePending
}

var pendingMobile = &mobilePendings{byID: map[string]mobilePending{}}

func (p *mobilePendings) put(v mobilePending, now time.Time) (string, error) {
	id, err := randomString()
	if err != nil {
		return "", err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, old := range p.byID {
		if now.After(old.expires) {
			delete(p.byID, k)
		}
	}
	p.byID[id] = v
	return id, nil
}

// take removes the entry and hands it to use before anyone else, such as drop, gets in.
func (p *mobilePendings) take(id, token string, now time.Time, use func(mobilePending)) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	v, ok := p.byID[id]
	if !ok || now.After(v.expires) || subtle.ConstantTimeCompare([]byte(v.token), []byte(token)) != 1 {
		return false
	}
	delete(p.byID, id)
	use(v)
	return true
}

func (p *mobilePendings) drop(userID int64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	maps.DeleteFunc(p.byID, func(_ string, v mobilePending) bool { return v.userID == userID })
}

var mobileConfirmPage = template.Must(template.New("m").Parse(`<!DOCTYPE html>
<html lang="vi"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>Đăng nhập ứng dụng Artifold</title>
<main>
<h1>Đăng nhập ứng dụng Artifold với tài khoản {{.Email}}?</h1>
<p>Chỉ bấm Đăng nhập nếu chính bạn vừa mở đăng nhập từ ứng dụng Artifold trên máy này.</p>
<form method="post" action="/auth/mobile/confirm">
<input type="hidden" name="t" value="{{.Token}}">
<button type="submit">Đăng nhập</button>
</form>
</main></html>`))

// askMobileConfirm holds a finished mobile sign-in until the person confirms it on our own page.
func (f *Flow) askMobileConfirm(w http.ResponseWriter, u User, passkeyID int64, challenge string, from signIn) {
	now := time.Now()
	token, err := randomString()
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	id, err := pendingMobile.put(mobilePending{userID: u.ID, passkeyID: passkeyID, email: u.Email, challenge: challenge, token: token, expires: now.Add(mobilePendingTTL), from: from}, now)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: mobilePendingCookie, Value: id, Path: "/", MaxAge: int(mobilePendingTTL.Seconds()),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := mobileConfirmPage.Execute(w, confirmView{Email: u.Email, Token: token}); err != nil {
		log.Printf("mobile confirm page: %v", err)
	}
}

type confirmView struct{ Email, Token string }

// MobileConfirm handles POST /auth/mobile/confirm: with the browser's pending cookie and the page's token it hands
// the app its one-time code.
func MobileConfirm(store *Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(mobilePendingCookie)
		if err != nil {
			http.Error(w, "đăng nhập đã hết hạn, hãy thử lại từ ứng dụng", http.StatusForbidden)
			return
		}
		var code string
		if !pendingMobile.take(c.Value, r.PostFormValue("t"), time.Now(), func(v mobilePending) {
			code, err = store.createMobileCode(r.Context(), v.userID, v.passkeyID, v.challenge, v.from)
		}) {
			http.Error(w, "đăng nhập đã hết hạn, hãy thử lại từ ứng dụng", http.StatusForbidden)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: mobilePendingCookie, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode})
		if err != nil {
			log.Printf("mobile code: %v", err)
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, mobileRedirect+"?code="+url.QueryEscape(code), http.StatusFound)
	}
}
