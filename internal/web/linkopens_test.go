package web

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

var waitMs = regexp.MustCompile(`data-wait-ms="(\d+)" data-href="([^"]+)"`)

func openLink(t *testing.T, e testEnv, id string) {
	t.Helper()
	if _, err := e.db.Exec(`UPDATE page_links SET opens_at = ? WHERE page_id = ?`, time.Now().Add(-time.Second).Unix(), id); err != nil {
		t.Fatal(err)
	}
}

func TestWaitingLinkTellsOnlyItsTime(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "Secret plan")
	opens := time.Now().Add(60 * 24 * time.Hour).Truncate(time.Second)
	setOpts(t, e, owner, p.ID, pages.LinkUpdate{OpensAt: opens, GuestComments: true, Password: "đúng rồi nhé"})
	pub, v := "/p/"+tok, newVisitor(e.srv, "198.51.100.1")
	comment := url.Values{"name": {"An"}, "body": {"hi"}, "gt": {guestFormToken(testCfg.SigningKey, tok)}}
	screen := anon(e.srv, pub)
	body := screen.Body.String()
	m := waitMs.FindStringSubmatch(body)
	if screen.Code != http.StatusForbidden || m == nil || m[2] != pub || !strings.Contains(body, "Liên kết chưa mở") ||
		!strings.Contains(body, `datetime="`+opens.UTC().Format(time.RFC3339)+`"`) {
		t.Fatalf("waiting screen = %d %s", screen.Code, body)
	}
	if ms, _ := strconv.ParseInt(m[1], 10, 64); ms < time.Until(opens).Milliseconds() || ms > time.Until(opens).Milliseconds()+60_000 {
		t.Errorf("waits %d ms for %v", ms, time.Until(opens))
	}
	if cc := screen.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control %q", cc)
	}
	all := []string{body}
	for _, path := range []string{pub + "/frame-url", pub + "/attachments"} {
		w := anon(e.srv, path)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s = %d", path, w.Code)
		}
		all = append(all, w.Body.String())
	}
	for path, form := range map[string]url.Values{pub + "/unlock": {"password": {"đúng rồi nhé"}}, pub + "/comments": comment} {
		w := v.send(http.MethodPost, path, form)
		if w.Code != http.StatusForbidden || len(w.Result().Cookies()) != 0 || !strings.Contains(w.Body.String(), `data-href="`+pub+`"`) {
			t.Errorf("%s = %d %v", path, w.Code, w.Result().Cookies())
		}
		all = append(all, w.Body.String())
	}
	embed := anon(e.srv, pub+"?embed=1")
	if m := waitMs.FindStringSubmatch(embed.Body.String()); m == nil || m[2] != pub+"?embed=1" || !strings.Contains(embed.Header().Get("Content-Security-Policy"), "frame-ancestors *") {
		t.Errorf("embedded waiting screen = %s", embed.Body)
	}
	for _, text := range append(all, embed.Body.String()) {
		for _, leak := range []string{"Secret plan", p.ID, "og:", "<iframe", "/t/", `type="password"`, "Mật khẩu"} {
			if strings.Contains(text, leak) {
				t.Errorf("a waiting link shows %q:\n%s", leak, text)
			}
		}
	}
	if w := anon(e.srv, pub+"x"); w.Code != http.StatusNotFound {
		t.Errorf("wrong token = %d", w.Code)
	}
	openLink(t, e, p.ID)
	if w := anon(e.srv, pub); w.Code != http.StatusUnauthorized || !strings.Contains(w.Body.String(), `type="password"`) {
		t.Errorf("at the time the password is asked: %d", w.Code)
	}
}

func TestWaitingScreenNeverAsksInALoop(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "P")
	if _, err := e.db.Exec(`UPDATE page_links SET opens_at = ? WHERE page_id = ?`, time.Now().Add(time.Second).Unix(), p.ID); err != nil {
		t.Fatal(err)
	}
	w := anon(e.srv, "/p/"+tok)
	if w.Code == http.StatusOK {
		t.Skip("the second passed")
	}
	if m := waitMs.FindStringSubmatch(w.Body.String()); m == nil || len(m[1]) < 4 {
		t.Errorf("waits %v, want at least a second", m)
	}
}

func TestShareDialogOpeningTime(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "owner@x.com")
	p, tok := linkFor(t, e, owner, "Kế hoạch")
	save := func(form url.Values) (int, string) {
		w := owner.do(http.MethodPost, "/a/"+p.ID+"/public/options", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", true, "HX-Request", "true")
		return w.Code, w.Body.String()
	}
	stored := func() time.Time {
		o, err := e.ps.PublicLinkOptions(context.Background(), owner.user, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		return o.OpensAt
	}
	opens := time.Now().Add(26 * time.Hour).UTC().Truncate(time.Second)
	text := opens.Format("2006-01-02T15:04:05.000Z")
	code, body := save(url.Values{"expires": {""}, "opens": {text}})
	if code != http.StatusOK || !stored().Equal(opens) || !strings.Contains(body, "data-link-opens") || !strings.Contains(body, "Mở lúc") ||
		!strings.Contains(body, `name="opens" value="`+opens.Format(time.RFC3339)+`"`) || strings.Contains(body, "trang web đã xuất bản") {
		t.Fatalf("scheduled = %d %v %s", code, stored(), body)
	}
	if code, _ := save(url.Values{"expires": {""}, "guests": {"1"}}); code != http.StatusOK || !stored().Equal(opens) {
		t.Errorf("a form without the field opened the link: %d %v", code, stored())
	}
	if code, body := save(url.Values{"expires": {time.Now().In(pages.LinkZone).Format("2006-01-02")}, "opens": {text}}); code != http.StatusBadRequest || !strings.Contains(body, "trước khi liên kết hết hạn") {
		t.Errorf("opening after the expiry = %d %s", code, body)
	}
	slug, title, on := "so-tay", "Sổ tay", true
	st, err := e.ps.WriteSite(context.Background(), owner.user, 0, pages.SitePatch{Slug: &slug, Title: &title, Published: &on, Nav: &[]pages.SiteNav{{PageID: p.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	if body := owner.get("/a/" + p.ID + "/share").Body.String(); !strings.Contains(body, "trang web đã xuất bản") {
		t.Error("the dialog hides that the site ignores the time")
	}
	if body := owner.get("/sites/" + strconv.FormatInt(st.ID, 10)).Body.String(); !strings.Contains(body, "giờ mở hoặc ngày hết hạn") {
		t.Error("the site screen does not warn about the page")
	}
	if w := anon(e.srv, "/s/so-tay/"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Kế hoạch") {
		t.Errorf("the site waits for the link: %d", w.Code)
	}
	if code, body := save(url.Values{"expires": {""}, "opens": {""}}); code != http.StatusOK || strings.Contains(body, "data-link-opens") {
		t.Errorf("opened now = %d", code)
	}
	if w := anon(e.srv, "/p/"+tok); w.Code != http.StatusOK {
		t.Errorf("after removing the time = %d", w.Code)
	}
}

func TestOpeningADashboardLinkSoonerAsks(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	owner := e.login(t, "owner@example.com")
	page := func(title, runtime string) string {
		p, err := e.ps.Create(ctx, owner.user, title, []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/` + runtime + `@1.js"></script>`)}})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	fund, dash := page("Sổ quỹ", "sheet"), page("Báo cáo", "dashboard")
	card, err := json.Marshal(dashboard.Card{Type: "kpi", W: 3, H: 2, Source: &dashboard.Source{Page: fund, Kind: sheet.Kind.Name, Range: "A1", Agg: "sum"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.live.Update(ctx, owner.user.ID, dash, dashboard.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "cards", ID: "c1", Data: card}, {Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":1}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.EnablePublicLink(ctx, owner.user, dash); err != nil {
		t.Fatal(err)
	}
	setOpts(t, e, owner, dash, pages.LinkUpdate{OpensAt: time.Now().Add(time.Hour)})
	save := func(form string) string {
		return owner.do(http.MethodPost, "/a/"+dash+"/public/options", strings.NewReader(form), "application/x-www-form-urlencoded", true, "HX-Request", "true").Body.String()
	}
	waits := func() bool {
		o, err := e.ps.PublicLinkOptions(ctx, owner.user, dash)
		return err == nil && !o.OpensAt.IsZero()
	}
	body := save("expires=&opens=")
	m := confirmField.FindStringSubmatch(body)
	if m == nil || !waits() || !strings.Contains(body, "Sổ quỹ") || !strings.Contains(body, `name="opens" value=""`) {
		t.Fatalf("opening now = %s", body)
	}
	if body = save("expires=&opens=&confirm=" + m[1]); waits() || confirmField.MatchString(body) {
		t.Fatalf("confirmed = %s", body)
	}
}

func TestQRCodeOfThePublicLink(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com")
	p := owner.create("Vé <vào> cửa")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, viewer.user.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	base := "/a/" + p.ID + "/public/qr"
	for _, path := range []string{base, base + ".svg", base + ".png"} {
		if w := owner.get(path); w.Code != http.StatusNotFound {
			t.Errorf("%s with the link off = %d", path, w.Code)
		}
	}
	tok, err := e.ps.EnablePublicLink(context.Background(), owner.user, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{base, base + ".svg", base + ".png"} {
		if w := viewer.get(path); w.Code == http.StatusOK {
			t.Errorf("an editor reads the link from %s", path)
		}
		if w := owner.get(path); w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s = %d %q", path, w.Code, w.Header().Get("Cache-Control"))
		}
	}
	if w := owner.get(base + ".svg"); w.Header().Get("Content-Type") != "image/svg+xml" || !strings.HasPrefix(w.Body.String(), "<svg ") {
		t.Errorf("svg = %q", w.Header().Get("Content-Type"))
	}
	if _, err := png.Decode(bytes.NewReader(owner.get(base + ".png").Body.Bytes())); err != nil {
		t.Errorf("png = %v", err)
	}
	sheet := owner.get(base).Body.String()
	if !strings.Contains(sheet, "Vé &lt;vào&gt; cửa") || !strings.Contains(sheet, testCfg.AppOrigin+"/p/"+tok) || strings.Contains(sheet, "sidebar") {
		t.Errorf("print sheet = %s", sheet)
	}
	if dialog := owner.get("/a/" + p.ID + "/share").Body.String(); !strings.Contains(dialog, base+".svg") || !strings.Contains(dialog, base+`.png" download`) {
		t.Error("the share dialog has no QR code")
	}
}
