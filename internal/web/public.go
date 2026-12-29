package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

// Public links are served without a session. Content still comes only from the content origin
// under short-lived signed tokens, so after a revoke an open tab keeps working until its token expires.

const (
	unlockPerIP        = 5
	unlockWindow       = 15 * time.Minute
	unlockLinkFailures = 10
	unlockLinkLock     = time.Hour
	guestPerMinute     = 5
	linkCookie         = "tp_link"
	linkCookieTTL      = 12 * time.Hour
)

type linkView struct {
	Expired, Locked, Embed, Guests, HasPassword bool
	PageLocked, OnSite                          bool
	Error, GuestToken, ExpiresDate              string
	OpensAt                                     time.Time
	WaitMs                                      int64
	Path                                        string
}

type linkHandlers struct {
	pageHandlers
	unlockIP, unlockFails, guests, guestLinks *ratelimit.Limiter
}

func newLinkHandlers(ph pageHandlers) linkHandlers {
	return linkHandlers{ph,
		ratelimit.New(unlockPerIP, unlockWindow, time.Now),
		ratelimit.New(unlockLinkFailures, unlockLinkLock, time.Now),
		ratelimit.New(guestPerMinute, time.Minute, time.Now),
		ratelimit.New(pages.GuestCommentsPerLinkHour, time.Hour, time.Now)}
}

func publicHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Referrer-Policy", "no-referrer") // the link token is in the path
	h.Set("Cache-Control", "no-store")
	h.Set("X-Robots-Tag", "noindex")
}

func allowEmbed(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", strings.Replace(h.Get("Content-Security-Policy"), "frame-ancestors 'none'", "frame-ancestors *", 1))
	h.Del("X-Frame-Options")
}

func isEmbed(r *http.Request) bool {
	return r.URL.Query().Get("embed") == "1" || r.PostFormValue("embed") == "1"
}

func (h linkHandlers) lookup(w http.ResponseWriter, r *http.Request, plain bool) (pages.PublicPage, bool) {
	publicHeaders(w)
	p, err := h.d.Pages.PublicPage(r.Context(), r.PathValue("token"))
	var pending *pages.LinkPendingError
	switch {
	case err == nil:
		return p, true
	case errors.Is(err, pages.ErrLinkExpired):
		if plain {
			http.Error(w, "link expired", http.StatusGone)
		} else {
			render(w, "public", "layout", http.StatusGone, viewData{Lang: i18n.ForRequest(r, ""), Title: i18n.T(i18n.ForRequest(r, ""), "public.link_expired"), Link: linkView{Expired: true}})
		}
	case errors.As(err, &pending) && plain:
		http.Error(w, i18n.T(reqLang(r), "public.not_open_yet"), http.StatusForbidden)
	case errors.As(err, &pending):
		h.waiting(w, r, pending.OpensAt)
	case !errors.Is(err, pages.ErrNotFound):
		log.Printf("public link: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
	case plain || r.Header.Get("X-Requested-With") == "fetch":
		http.Error(w, "page not found", http.StatusNotFound)
	default:
		render(w, "error", "layout", http.StatusNotFound, viewData{Lang: i18n.ForRequest(r, ""), Title: i18n.T(i18n.ForRequest(r, ""), "title.not_found"), Status: http.StatusNotFound, Msg: i18n.T(i18n.ForRequest(r, ""), "error.link_inactive")})
	}
	return p, false
}

func (h linkHandlers) waiting(w http.ResponseWriter, r *http.Request, opens time.Time) {
	lang, embed := i18n.ForRequest(r, ""), isEmbed(r)
	if embed {
		allowEmbed(w)
	}
	render(w, "public", "layout", http.StatusForbidden, viewData{Lang: lang, Title: i18n.T(lang, "public.not_open_yet"), Link: linkView{
		OpensAt: opens.UTC(), WaitMs: max(time.Until(opens).Milliseconds()+1, 1000), Path: publicPath(r.PathValue("token"), embed)}})
}

func (h linkHandlers) resolve(w http.ResponseWriter, r *http.Request, plain bool) (pages.PublicPage, bool) {
	p, ok := h.lookup(w, r, plain)
	if !ok || p.PasswordSalt == nil || h.unlocked(r, p.PasswordSalt) {
		return p, ok
	}
	if plain {
		http.Error(w, "password required", http.StatusUnauthorized)
	} else {
		h.passwordForm(w, r, http.StatusUnauthorized, "")
	}
	return p, false
}

func (h linkHandlers) passwordForm(w http.ResponseWriter, r *http.Request, status int, msg string) {
	v := viewData{Lang: i18n.ForRequest(r, ""), Title: i18n.T(i18n.ForRequest(r, ""), "title.password_required"), PublicToken: r.PathValue("token"), Link: linkView{Locked: true, Embed: isEmbed(r), Error: msg}}
	if v.Link.Embed {
		allowEmbed(w)
	}
	render(w, "public", "layout", status, v)
}

func linkMAC(key []byte, token string, salt []byte, exp string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("plink|" + token + "|" + base64.RawURLEncoding.EncodeToString(salt) + "|" + exp))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (h linkHandlers) unlocked(r *http.Request, salt []byte) bool {
	c, err := r.Cookie(linkCookie)
	if err != nil {
		return false
	}
	exp, mac, ok := strings.Cut(c.Value, ".")
	n, err := strconv.ParseInt(exp, 10, 64)
	if !ok || err != nil || time.Now().Unix() >= n {
		return false
	}
	return hmac.Equal([]byte(mac), []byte(linkMAC(h.d.Cfg.SigningKey, r.PathValue("token"), salt, exp)))
}

func (h linkHandlers) sameOrigin(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "same-origin" || (site == "" && r.Header.Get("Origin") == h.d.Cfg.AppOrigin)
}

func publicPath(token string, embed bool) string {
	if embed {
		return "/p/" + token + "?embed=1"
	}
	return "/p/" + token
}

func (h linkHandlers) unlock(w http.ResponseWriter, r *http.Request) {
	if !h.sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p, ok := h.lookup(w, r, false)
	if !ok {
		return
	}
	token, embed := r.PathValue("token"), isEmbed(r)
	if p.PasswordSalt == nil {
		http.Redirect(w, r, publicPath(token, embed), http.StatusSeeOther)
		return
	}
	if h.unlockFails.Spent(token) || !h.unlockIP.Allow(ratelimit.ClientIP(r)) {
		h.passwordForm(w, r, http.StatusTooManyRequests, i18n.Phrase(reqLang(r), "Thử quá nhiều lần. Hãy đợi 15 phút rồi thử lại."))
		return
	}
	right, err := h.d.Pages.CheckLinkPassword(r.Context(), token, r.PostFormValue("password"))
	if err != nil {
		log.Printf("public link password: %v", err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	if !right {
		h.unlockFails.Allow(token)
		h.passwordForm(w, r, http.StatusUnauthorized, i18n.Phrase(reqLang(r), "Mật khẩu không đúng."))
		return
	}
	exp := strconv.FormatInt(time.Now().Add(linkCookieTTL).Unix(), 10)
	http.SetCookie(w, &http.Cookie{Name: linkCookie, Value: exp + "." + linkMAC(h.d.Cfg.SigningKey, token, p.PasswordSalt, exp),
		Path: "/p/" + token, MaxAge: int(linkCookieTTL.Seconds()), Secure: true, HttpOnly: true, SameSite: http.SameSiteNoneMode, Partitioned: true})
	http.Redirect(w, r, publicPath(token, embed), http.StatusSeeOther)
}

func (h linkHandlers) linkFrameURL(p pages.PublicPage, shell bool) string {
	exp := time.Now().Add(h.d.Cfg.ContentTokenTTL)
	if !p.ExpiresAt.IsZero() && p.ExpiresAt.Before(exp) {
		exp = p.ExpiresAt
	}
	tok := content.Sign(h.d.Cfg.SigningKey, content.Token{PageID: p.ID, Version: p.CurrentVersion, Exp: exp, Public: true, LinkGen: p.Gen,
		Shell: shell && h.d.Pages.ShellVersion(p.ID, p.CurrentVersion)})
	return content.URL(h.d.Cfg.ContentOrigin, tok, "index.html")
}

func (h linkHandlers) publicView(w http.ResponseWriter, r *http.Request) {
	p, ok := h.resolve(w, r, false)
	if !ok {
		return
	}
	if h.d.Views != nil && r.Method == http.MethodGet {
		h.d.Views.Public(p.ID)
	}
	token := r.PathValue("token")
	v := viewData{Lang: i18n.ForRequest(r, ""), Title: p.Title, Page: pages.Page{Title: p.Title, LiveKind: p.LiveKind}, FrameURL: h.linkFrameURL(p, true),
		PublicToken: token, Live: p.LiveKind != "", Link: linkView{Embed: isEmbed(r), PageLocked: p.Locked}}
	v.RefreshMs, v.ShownVersion = h.d.frameTimes(r.Context(), p.ID, p.LiveKind, p.CurrentVersion)
	if v.Link.Embed {
		allowEmbed(w)
	}
	if p.GuestComments && p.LiveKind == "" {
		var err error
		if v.Comments, err = h.d.Pages.ListGuestComments(r.Context(), token); err != nil {
			h.fail(w, r, err)
			return
		}
		v.Link.Guests, v.Link.GuestToken = true, guestFormToken(h.d.Cfg.SigningKey, token)
	}
	render(w, "public", "layout", http.StatusOK, v)
}

func (h linkHandlers) publicFrameURLJSON(w http.ResponseWriter, r *http.Request) {
	if p, ok := h.resolve(w, r, true); ok {
		writeFrameURL(w, h.linkFrameURL(p, ownFrame(r)), p.CurrentVersion)
	}
}

func guestFormToken(key []byte, token string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte("pguest|" + token))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (h linkHandlers) guestComment(w http.ResponseWriter, r *http.Request) {
	token := r.PathValue("token")
	if !h.sameOrigin(r) || !hmac.Equal([]byte(r.PostFormValue("gt")), []byte(guestFormToken(h.d.Cfg.SigningKey, token))) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	p, ok := h.resolve(w, r, false)
	if !ok {
		return
	}
	if !p.GuestComments || p.LiveKind != "" {
		http.Error(w, "guest comments are off", http.StatusForbidden)
		return
	}
	if !h.guests.Allow(ratelimit.ClientIP(r) + "|" + token) {
		http.Error(w, i18n.Phrase(reqLang(r), "Bạn bình luận quá nhanh, hãy đợi một phút."), http.StatusTooManyRequests)
		return
	}
	if !h.guestLinks.Allow(token) {
		http.Error(w, i18n.Phrase(reqLang(r), "Trang đang nhận quá nhiều bình luận của khách, hãy thử lại sau."), http.StatusTooManyRequests)
		return
	}
	if _, err := h.d.Pages.AddGuestComment(r.Context(), token, r.PostFormValue("name"), r.PostFormValue("body")); errors.Is(err, pages.ErrGuestLimit) {
		http.Error(w, i18n.LocalizePage(err, reqLang(r)), http.StatusTooManyRequests)
		return
	} else if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, publicPath(token, isEmbed(r))+"#comments", http.StatusSeeOther)
}

func (h pageHandlers) setPublicLink(r *http.Request, u auth.User, id string) error {
	if r.PostFormValue("on") == "1" {
		_, err := dashboard.EnableLink(r.Context(), h.d.Live, h.d.Pages, u, id, pages.LinkPatch{}, r.PostFormValue("confirm"))
		return err
	}
	return h.d.Pages.DisablePublicLink(r.Context(), u, id)
}

func (h pageHandlers) setLinkOptions(r *http.Request, u auth.User, id string) error {
	password := r.PostFormValue("password")
	field := func(name string) *string {
		if !r.PostForm.Has(name) {
			return nil
		}
		v := r.PostForm.Get(name)
		return &v
	}
	patch := pages.LinkPatch{Expires: field("expires"), OpensAt: field("opens"), Password: password, ClearPassword: r.PostForm.Get("clear_password") == "1"}
	if v := field("guests"); v != nil {
		on := *v == "1"
		patch.GuestComments = &on
	}
	if err := dashboard.ConfirmLinkTimes(r.Context(), h.d.Live, h.d.Pages, u, id, patch.Expires, patch.OpensAt, r.PostForm.Get("confirm")); err != nil {
		return err
	}
	_, err := h.d.Pages.PatchPublicLinkOptions(r.Context(), u, id, patch)
	return err
}

func (h pageHandlers) shareLink(r *http.Request, v *viewData) error {
	o, err := h.d.Pages.PublicLinkOptions(r.Context(), v.User, v.Page.ID)
	if err != nil {
		return err
	}
	v.PublicToken = o.Token
	v.Link = linkView{HasPassword: o.HasPassword, Guests: o.GuestComments, OpensAt: o.OpensAt}
	if o.Token != "" {
		if v.Link.OnSite, err = h.d.Pages.OnPublishedSite(r.Context(), v.Page.ID); err != nil {
			return err
		}
	}
	if !o.ExpiresAt.IsZero() {
		v.Link.ExpiresDate = o.ExpiresAt.In(pages.LinkZone).AddDate(0, 0, -1).Format("2006-01-02")
	}
	return nil
}

func (h pageHandlers) hideGuestComment(r *http.Request, u auth.User, id string) error {
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil {
		return pages.ErrNotFound
	}
	return h.d.Pages.HideGuestComment(r.Context(), u, id, cid, r.PostFormValue("hidden") == "1")
}

func (h pageHandlers) deleteGuestComment(r *http.Request, u auth.User, id string) error {
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil {
		return pages.ErrNotFound
	}
	return h.d.Pages.DeleteGuestComment(r.Context(), u, id, cid)
}
