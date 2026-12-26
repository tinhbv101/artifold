package web

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

type visitor struct {
	srv     http.Handler
	ip      string
	cookies []*http.Cookie
	hdr     map[string]string
}

func newVisitor(srv http.Handler, ip string) *visitor {
	return &visitor{srv: srv, ip: ip, hdr: map[string]string{"Sec-Fetch-Site": "same-origin"}}
}

func (v *visitor) send(method, path string, form url.Values) *httptest.ResponseRecorder {
	var r *http.Request
	if form == nil {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	r.Host = "localhost:8080"
	r.RemoteAddr = "127.0.0.1:4000"
	r.Header.Set("X-Forwarded-For", v.ip)
	for k, val := range v.hdr {
		r.Header.Set(k, val)
	}
	path = r.URL.Path
	for _, c := range v.cookies {
		if strings.HasPrefix(path, c.Path) {
			r.AddCookie(c)
		}
	}
	w := httptest.NewRecorder()
	v.srv.ServeHTTP(w, r)
	v.cookies = append(v.cookies, w.Result().Cookies()...)
	return w
}

func (v *visitor) get(path string) *httptest.ResponseRecorder {
	return v.send(http.MethodGet, path, nil)
}

func linkFor(t *testing.T, e testEnv, owner client, title string) (pages.Page, string) {
	t.Helper()
	p := owner.create(title)
	tok, err := e.ps.EnablePublicLink(context.Background(), owner.user, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	return p, tok
}

func setOpts(t *testing.T, e testEnv, owner client, id string, up pages.LinkUpdate) {
	t.Helper()
	if err := e.ps.SetPublicLinkOptions(context.Background(), owner.user, id, up); err != nil {
		t.Fatal(err)
	}
}

func expireLink(t *testing.T, e testEnv, id string) {
	t.Helper()
	if _, err := e.db.Exec(`UPDATE page_links SET expires_at = ? WHERE page_id = ?`, time.Now().Add(-time.Second).Unix(), id); err != nil {
		t.Fatal(err)
	}
}

func TestLinkExpiredBlocksEverything(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "Secret plan")
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{ExpiresAt: time.Now().Add(time.Hour), GuestComments: true})
	pub := "/p/" + tok

	src := iframeSrc.FindStringSubmatch(anon(e.srv, pub).Body.String())
	if src == nil {
		t.Fatal("no iframe before expiry")
	}
	ct := checkToken(t, html.UnescapeString(src[1]), p.ID, 1)
	if ct.Exp.After(time.Now().Add(time.Hour + time.Second)) {
		t.Errorf("content token outlives the link: %v", ct.Exp)
	}

	expireLink(t, e, p.ID)
	w := anon(e.srv, pub)
	if w.Code != http.StatusGone || !strings.Contains(w.Body.String(), "Liên kết đã hết hạn") || strings.Contains(w.Body.String(), "Secret plan") {
		t.Fatalf("expired view = %d %s", w.Code, w.Body)
	}
	if iframeSrc.MatchString(w.Body.String()) {
		t.Error("expired view still has a frame")
	}
	if w := anon(e.srv, pub+"/frame-url"); w.Code != http.StatusGone || strings.Contains(w.Body.String(), "/t/") {
		t.Errorf("expired frame-url = %d %s", w.Code, w.Body)
	}
	if w := anon(e.srv, pub+"?embed=1"); strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors *") {
		t.Error("expired embed relaxes frame-ancestors")
	}
	v := newVisitor(e.srv, "198.51.100.1")
	if w := v.send(http.MethodPost, pub+"/comments", url.Values{"name": {"An"}, "body": {"hi"}, "gt": {guestFormToken(testCfg.SigningKey, tok)}}); w.Code != http.StatusGone {
		t.Errorf("expired guest post = %d", w.Code)
	}
}

func TestLinkClipsContentTokenTTL(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "P")
	exp := time.Now().Add(2 * time.Minute)
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{ExpiresAt: exp})
	var got struct{ URL string }
	if err := json.NewDecoder(anon(e.srv, "/p/"+tok+"/frame-url").Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	ct := checkToken(t, got.URL, p.ID, 1)
	if ct.Exp.Unix() > exp.Unix() {
		t.Errorf("token exp %v after link exp %v", ct.Exp, exp)
	}
	seg := strings.SplitN(strings.TrimPrefix(got.URL, testCfg.ContentOrigin+"/t/"), "/", 2)[0]
	if _, err := content.Verify(testCfg.SigningKey, seg, exp.Add(time.Second)); err == nil {
		t.Error("content token still valid after the link expired")
	}
}

func TestLinkPasswordGate(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "Locked page")
	_, tok2 := linkFor(t, e, owner, "Other")
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{Password: "đúng rồi", GuestComments: true})
	pub := "/p/" + tok

	v := newVisitor(e.srv, "198.51.100.1")
	w := v.get(pub)
	body := w.Body.String()
	if w.Code != http.StatusUnauthorized || iframeSrc.MatchString(body) || strings.Contains(body, "/t/") || strings.Contains(body, "Locked page") {
		t.Fatalf("locked view = %d %s", w.Code, body)
	}
	if !strings.Contains(body, `name="password"`) {
		t.Error("no password form")
	}
	if w := v.get(pub + "/frame-url"); w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "/t/") {
		t.Errorf("locked frame-url = %d %s", w.Code, w.Body)
	}
	if w := v.send(http.MethodPost, pub+"/comments", url.Values{"name": {"An"}, "body": {"hi"}, "gt": {guestFormToken(testCfg.SigningKey, tok)}}); w.Code != http.StatusUnauthorized {
		t.Errorf("locked guest post = %d", w.Code)
	}

	cross := newVisitor(e.srv, "198.51.100.2")
	cross.hdr = map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example.test"}
	if w := cross.send(http.MethodPost, pub+"/unlock", url.Values{"password": {"đúng rồi"}}); w.Code != http.StatusForbidden || len(cross.cookies) != 0 {
		t.Errorf("cross-site unlock = %d", w.Code)
	}

	if w := v.send(http.MethodPost, pub+"/unlock", url.Values{"password": {"sai"}}); w.Code != http.StatusUnauthorized || len(v.cookies) != 0 {
		t.Errorf("wrong password = %d, cookies %v", w.Code, v.cookies)
	}
	w = v.send(http.MethodPost, pub+"/unlock", url.Values{"password": {"đúng rồi"}})
	if w.Code != http.StatusSeeOther || len(v.cookies) != 1 {
		t.Fatalf("right password = %d, cookies %v", w.Code, v.cookies)
	}
	c := v.cookies[0]
	if c.Path != pub || !c.HttpOnly || !c.Secure {
		t.Errorf("cookie = %+v", c)
	}
	if w := v.get(pub); w.Code != http.StatusOK || !iframeSrc.MatchString(w.Body.String()) {
		t.Fatalf("unlocked view = %d", w.Code)
	}
	if w := v.get(pub + "/frame-url"); w.Code != http.StatusOK {
		t.Errorf("unlocked frame-url = %d", w.Code)
	}

	setOpts(t, e, owner, p.ID, pages.LinkUpdate{Password: "mật khẩu mới"})
	if w := v.get(pub); w.Code != http.StatusUnauthorized {
		t.Errorf("old cookie after password change = %d", w.Code)
	}
	moved := &http.Cookie{Name: c.Name, Value: c.Value, Path: "/p/" + tok2}
	setOpts(t, e, owner, mustID(t, e, owner, tok2), pages.LinkUpdate{Password: "đúng rồi"})
	other := newVisitor(e.srv, "198.51.100.3")
	other.cookies = []*http.Cookie{moved}
	if w := other.get("/p/" + tok2); w.Code != http.StatusUnauthorized {
		t.Errorf("cookie replayed on another link = %d", w.Code)
	}
}

func mustID(t *testing.T, e testEnv, owner client, tok string) string {
	t.Helper()
	pp, err := e.ps.PublicPage(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	return pp.ID
}

func TestLinkPasswordRateLimit(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "P")
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{Password: "đúng rồi"})
	pub := "/p/" + tok
	v := newVisitor(e.srv, "198.51.100.1")
	for i := range unlockPerIP {
		if w := v.send(http.MethodPost, pub+"/unlock", url.Values{"password": {"sai"}}); w.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d = %d", i, w.Code)
		}
	}
	if w := v.send(http.MethodPost, pub+"/unlock", url.Values{"password": {"đúng rồi"}}); w.Code != http.StatusTooManyRequests || len(v.cookies) != 0 {
		t.Errorf("over the IP limit = %d", w.Code)
	}
	for i := range unlockLinkFailures - unlockPerIP {
		ip := "203.0.113." + strconv.Itoa(i+1)
		if w := newVisitor(e.srv, ip).send(http.MethodPost, pub+"/unlock", url.Values{"password": {"sai"}}); w.Code != http.StatusUnauthorized {
			t.Fatalf("failure %d from %s = %d", i, ip, w.Code)
		}
	}
	fresh := newVisitor(e.srv, "192.0.2.77")
	if w := fresh.send(http.MethodPost, pub+"/unlock", url.Values{"password": {"đúng rồi"}}); w.Code != http.StatusTooManyRequests {
		t.Errorf("after %d failures on the link = %d", unlockLinkFailures, w.Code)
	}
	if unlockLinkLock != time.Hour {
		t.Errorf("link lock = %v, want 1h", unlockLinkLock)
	}
}

func TestLinkUnlockSuccessesDoNotLockTheLink(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "P")
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{Password: "đúng rồi"})
	for i := range 3 * unlockLinkFailures {
		v := newVisitor(e.srv, "203.0.113."+strconv.Itoa(i+1))
		if w := v.send(http.MethodPost, "/p/"+tok+"/unlock", url.Values{"password": {"đúng rồi"}}); w.Code != http.StatusSeeOther {
			t.Fatalf("unlock %d = %d", i, w.Code)
		}
	}
}

func TestLinkEmbed(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "P")
	pub := "/p/" + tok
	w := anon(e.srv, pub+"?embed=1")
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors *;") || w.Header().Get("X-Frame-Options") != "" {
		t.Fatalf("embed headers = %d %v", w.Code, w.Header())
	}
	if !iframeSrc.MatchString(w.Body.String()) {
		t.Error("embed view has no frame")
	}
	for _, path := range []string{pub, "/p/nope?embed=1", pub + "/frame-url?embed=1"} {
		w := anon(e.srv, path)
		if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("%s relaxes frame-ancestors", path)
		}
	}
	if w := owner.get("/a/" + p.ID + "?embed=1"); w.Header().Get("Content-Security-Policy") != appCSP || w.Header().Get("X-Frame-Options") != "DENY" {
		t.Error("member page relaxes framing")
	}
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{Password: "đúng rồi"})
	v := newVisitor(e.srv, "198.51.100.1")
	if w := v.get(pub + "?embed=1"); w.Code != http.StatusUnauthorized || !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors *;") {
		t.Errorf("embed password form = %d", w.Code)
	}
	if w := v.send(http.MethodPost, pub+"/unlock", url.Values{"password": {"đúng rồi"}, "embed": {"1"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != pub+"?embed=1" {
		t.Errorf("embed unlock = %d %q", w.Code, w.Header().Get("Location"))
	}
	if len(v.cookies) != 1 || v.cookies[0].SameSite != http.SameSiteNoneMode || !v.cookies[0].Partitioned {
		t.Errorf("unlock cookie must work inside a cross-site frame: %+v", v.cookies)
	}
	if !strings.Contains(owner.get("/a/"+p.ID+"/share").Body.String(), "?embed=1") {
		t.Error("share dialog lacks the embed code")
	}
}

func TestGuestCommentsPlain(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer, editor := e.login(t, "owner@x.com"), e.login(t, "v@x.com"), e.login(t, "ed@x.com")
	p, tok := linkFor(t, e, owner, "P")
	ctx := context.Background()
	for _, s := range []struct {
		c client
		r pages.Role
	}{{viewer, pages.RoleView}, {editor, pages.RoleEdit}} {
		if err := e.ps.SetShare(ctx, owner.user, p.ID, s.c.user.Email, s.r); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.ps.AddComment(ctx, viewer.user, p.ID, "member secret"); err != nil {
		t.Fatal(err)
	}
	pub := "/p/" + tok
	gt := guestFormToken(testCfg.SigningKey, tok)
	post := func(v *visitor, name, body, token string) int {
		return v.send(http.MethodPost, pub+"/comments", url.Values{"name": {name}, "body": {body}, "gt": {token}}).Code
	}
	v := newVisitor(e.srv, "198.51.100.1")
	if body := v.get(pub).Body.String(); strings.Contains(body, `name="body"`) || strings.Contains(body, "member secret") {
		t.Error("guest form shown while guests are off, or member comment leaked")
	}
	if code := post(v, "An", "hi", gt); code != http.StatusForbidden {
		t.Errorf("guests off = %d", code)
	}
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{GuestComments: true})

	cross := newVisitor(e.srv, "198.51.100.2")
	cross.hdr = map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example.test"}
	if code := post(cross, "An", "csrf", gt); code != http.StatusForbidden {
		t.Errorf("cross-site post = %d", code)
	}
	if code := post(v, "An", "no token", ""); code != http.StatusForbidden {
		t.Errorf("missing form token = %d", code)
	}
	if code := post(v, "An", "other token", guestFormToken(testCfg.SigningKey, "x")); code != http.StatusForbidden {
		t.Errorf("wrong form token = %d", code)
	}
	if code := post(v, strings.Repeat("n", 51), "x", gt); code != http.StatusBadRequest {
		t.Errorf("long name = %d", code)
	}
	if code := post(v, "An", "Chào @owner@x.com", gt); code != http.StatusSeeOther {
		t.Fatalf("guest post = %d", code)
	}
	body := v.get(pub).Body.String()
	if !strings.Contains(body, "Chào @owner@x.com") || strings.Contains(body, "member secret") || strings.Contains(body, "v@x.com") {
		t.Errorf("public comments wrong: %s", body)
	}
	member := viewer.get("/a/" + p.ID).Body.String()
	if !strings.Contains(member, "Chào @owner@x.com") || !strings.Contains(member, "Khách") {
		t.Error("member view lacks the guest comment marked Khách")
	}
	cs, _ := e.ps.ListComments(ctx, owner.user, p.ID)
	var gid int64
	for _, c := range cs {
		if c.Guest {
			gid = c.ID
		}
	}
	path := "/a/" + p.ID + "/guest-comments/" + strconv.FormatInt(gid, 10)
	if w := viewer.form(path+"/hide", url.Values{"hidden": {"1"}}); w.Code != http.StatusForbidden {
		t.Errorf("viewer hide = %d", w.Code)
	}
	if w := editor.form(path+"/hide", url.Values{"hidden": {"1"}}); w.Code != http.StatusSeeOther && w.Code != http.StatusOK {
		t.Errorf("editor hide = %d", w.Code)
	}
	if strings.Contains(v.get(pub).Body.String(), "Chào @owner@x.com") {
		t.Error("hidden comment still public")
	}
	if w := owner.form(path+"/delete", url.Values{}); w.Code != http.StatusSeeOther && w.Code != http.StatusOK {
		t.Errorf("owner delete = %d", w.Code)
	}

	for i := 0; i < guestPerMinute; i++ {
		post(v, "An", "spam", gt)
	}
	if code := post(v, "An", "one more", gt); code != http.StatusTooManyRequests {
		t.Errorf("over the guest limit = %d", code)
	}
	if code := post(newVisitor(e.srv, "198.51.100.9"), "Bình", "khác IP", gt); code != http.StatusSeeOther {
		t.Errorf("another IP = %d", code)
	}
}

func TestLinkOptionsForm(t *testing.T) {
	e := newTestEnv(t)
	owner, editor := e.login(t, "owner@x.com"), e.login(t, "ed@x.com")
	p, _ := linkFor(t, e, owner, "P")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, editor.user.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	path := "/a/" + p.ID + "/public/options"
	if w := editor.form(path, url.Values{"guests": {"1"}}); w.Code != http.StatusForbidden {
		t.Errorf("editor options = %d", w.Code)
	}
	day := time.Now().In(pages.LinkZone).AddDate(0, 0, 3).Format("2006-01-02")
	w := owner.form(path, url.Values{"expires": {day}, "password": {"đúng rồi"}, "guests": {"1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("options = %d %s", w.Code, w.Body)
	}
	o, err := e.ps.PublicLinkOptions(context.Background(), owner.user, p.ID)
	if err != nil || !o.HasPassword || !o.GuestComments {
		t.Fatalf("stored = %+v, %v", o, err)
	}
	if got := o.ExpiresAt.In(pages.LinkZone); got.Format("2006-01-02 15:04") != time.Now().In(pages.LinkZone).AddDate(0, 0, 4).Format("2006-01-02")+" 00:00" {
		t.Errorf("expiry = %v, want the end of %s", got, day)
	}
	if !strings.Contains(w.Body.String(), `value="`+day+`"`) {
		t.Error("dialog does not show the expiry date")
	}
	if w := owner.form(path, url.Values{"expires": {"2001-01-01"}}); w.Code != http.StatusBadRequest {
		t.Errorf("past date = %d", w.Code)
	}
	if w := owner.form(path, url.Values{"clear_password": {"1"}, "expires": {""}, "guests": {"0"}}); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	if o, _ := e.ps.PublicLinkOptions(context.Background(), owner.user, p.ID); o.HasPassword || o.GuestComments || !o.ExpiresAt.IsZero() {
		t.Errorf("after clearing = %+v", o)
	}
}
