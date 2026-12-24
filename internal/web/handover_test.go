package web

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"teampages/internal/pages"
)

var confirmRe = regexp.MustCompile(`name="confirm" value="([0-9a-f]+)"`)

func text(body string) string { return html.UnescapeString(body) }

func (c client) confirmHandover(path string, v url.Values) url.Values {
	c.t.Helper()
	w := c.form(path, v)
	m := confirmRe.FindStringSubmatch(w.Body.String())
	if w.Code != http.StatusOK || m == nil {
		c.t.Fatalf("no confirmation: %d %s", w.Code, w.Body)
	}
	v.Set("confirm", m[1])
	return v
}

func ownerIs(t *testing.T, e testEnv, id string, want int64) {
	t.Helper()
	if got, _, err := e.ps.OwnerVersion(context.Background(), id); err != nil || got != want {
		t.Errorf("%s belongs to %d, want %d (%v)", id, got, want, err)
	}
}

func TestOwnerHandsAPageOver(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@x.com"), e.login(t, "binh@x.com")
	p := an.create("Kế hoạch")
	if _, err := e.ps.EnablePublicLink(context.Background(), an.user, p.ID); err != nil {
		t.Fatal(err)
	}
	link := "/handover?page=" + p.ID
	if body := an.get("/a/" + p.ID + "/share").Body.String(); !strings.Contains(body, link) {
		t.Error("the share dialog has no way to change the owner")
	}
	if body := text(an.get(link).Body.String()); !strings.Contains(body, "Kế hoạch") || !strings.Contains(body, `name="email"`) || !strings.Contains(body, `name="below"`) {
		t.Errorf("form = %s", body)
	}
	if _, err := e.db.Exec(`INSERT INTO webhooks_out(owner_id, page_id, url, events, secret, created_at) VALUES (?1, ?2, 'https://x.example.com', '', x'00', 1), (?1, ?2, 'https://y.example.com', '', x'00', 1)`, an.user.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO webhooks_in(owner_id, page_id, name, token_hash, target, mapping, created_at) VALUES (?, ?, 'h', 'x', 'sheet', '{}', 1)`, an.user.ID, p.ID); err != nil {
		t.Fatal(err)
	}
	v := url.Values{"page": {p.ID}, "email": {"binh@x.com"}, "keep": {"view"}}
	asked := text(an.form("/handover", v).Body.String())
	for _, want := range []string{"binh@x.com", "Kế hoạch", "liên kết công khai", "Chỉ chủ mới chuyển lại được",
		"Vẫn chạy: 2 tự động hoá hoặc webhook của an@x.com", "Dừng: 1 tự động hoá hoặc webhook của an@x.com", "vừa dung lượng"} {
		if !strings.Contains(asked, want) {
			t.Errorf("the confirmation lacks %q", want)
		}
	}
	ownerIs(t, e, p.ID, an.user.ID)
	an.confirmHandover("/handover", v)
	if err := e.ps.DisablePublicLink(context.Background(), an.user, p.ID); err != nil {
		t.Fatal(err)
	}
	if w := an.form("/handover", v); w.Code != http.StatusConflict || !strings.Contains(text(w.Body.String()), "vừa thay đổi") || !confirmRe.MatchString(w.Body.String()) {
		t.Errorf("after a change: %d", w.Code)
	}
	ownerIs(t, e, p.ID, an.user.ID)
	v.Del("confirm")
	if w := an.form("/handover", an.confirmHandover("/handover", v)); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/activity" {
		t.Errorf("handover = %d %s", w.Code, w.Header().Get("Location"))
	}
	ownerIs(t, e, p.ID, binh.user.ID)
	if w := an.get("/a/" + p.ID); w.Code != http.StatusOK {
		t.Errorf("the old owner kept view but gets %d", w.Code)
	}
	if w := an.get("/a/" + p.ID + "/share"); w.Code == http.StatusOK {
		t.Error("the old owner still opens the share dialog")
	}
}

func TestOwnerHandsSeveralPagesOver(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@x.com"), e.login(t, "binh@x.com")
	a, b, c := an.create("Trang A"), an.create("Trang B"), an.create("Trang C")
	foreign := binh.create("Của Bình")
	if body := text(an.get("/handover").Body.String()); !strings.Contains(body, "Trang A") || !strings.Contains(body, "Trang C") || strings.Contains(body, "Của Bình") {
		t.Errorf("list = %s", body)
	}
	v := url.Values{"page": {a.ID, b.ID}, "email": {"binh@x.com"}, "keep": {"none"}}
	an.form("/handover", an.confirmHandover("/handover", v))
	ownerIs(t, e, a.ID, binh.user.ID)
	ownerIs(t, e, b.ID, binh.user.ID)
	ownerIs(t, e, c.ID, an.user.ID)
	for name, bad := range map[string]url.Values{
		"someone else's page": {"page": {foreign.ID}, "email": {"an@x.com"}, "keep": {"edit"}},
		"no page":             {"email": {"binh@x.com"}, "keep": {"edit"}},
		"no person":           {"page": {c.ID}, "keep": {"edit"}},
		"a wrong role":        {"page": {c.ID}, "email": {"binh@x.com"}, "keep": {"owner"}},
	} {
		if w := an.form("/handover", bad); w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "Của Bình") {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	if w := an.get("/handover?page=" + foreign.ID); w.Code != http.StatusNotFound {
		t.Errorf("form for someone else's page: %d", w.Code)
	}
}

func TestAnOwnerSeesTheStorageLimitBeforeAskingAgain(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@x.com"), e.login(t, "binh@x.com")
	p := an.create("Nặng")
	if _, err := e.db.Exec(`UPDATE page_versions SET size_bytes = 5242880 WHERE page_id = ?`, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetQuota(context.Background(), e.login(t, "admin@example.com").user, binh.user.ID, 1<<20); err != nil {
		t.Fatal(err)
	}
	w := an.form("/handover", url.Values{"page": {p.ID}, "email": {"binh@x.com"}, "keep": {"edit"}})
	if body := text(w.Body.String()); !strings.Contains(body, pages.HumanBytes(5<<20)) || strings.Contains(body, pages.HumanBytes(1<<20)) || confirmRe.MatchString(body) {
		t.Errorf("%d %s", w.Code, body)
	}
}

func TestAdministratorHandsOverAMembersPagesWithoutTheirTitles(t *testing.T) {
	e := newTestEnv(t)
	admin, an, binh := e.login(t, "admin@example.com"), e.login(t, "an@x.com"), e.login(t, "binh@x.com")
	p, trashed := an.create("Bí mật lương"), an.create("Bí mật cũ")
	if err := e.ps.Delete(context.Background(), an.user, trashed.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.store.RemoveAllowed(context.Background(), "an@x.com"); err != nil {
		t.Fatal(err)
	}
	path := fmt.Sprintf("/admin/handover?user=%d", an.user.ID)
	if body := admin.get("/admin/storage").Body.String(); !strings.Contains(body, path) {
		t.Error("the storage list has no way to hand pages over")
	}
	v := url.Values{"user": {fmt.Sprint(an.user.ID)}, "email": {"binh@x.com"}, "keep": {"edit"}}
	for _, body := range []string{text(admin.get(path).Body.String()), text(admin.form("/admin/handover", v).Body.String())} {
		if strings.Contains(body, "Bí mật") || !strings.Contains(body, "an@x.com") {
			t.Errorf("body = %s", body)
		}
	}
	if w := binh.get(path); w.Code != http.StatusNotFound {
		t.Errorf("a member opens the administrator's screen: %d", w.Code)
	}
	if w := binh.form("/admin/handover", v); w.Code != http.StatusNotFound {
		t.Errorf("a member hands over another's pages: %d", w.Code)
	}
	if w := admin.form("/admin/handover", admin.confirmHandover("/admin/handover", v)); w.Code != http.StatusSeeOther {
		t.Errorf("handover = %d", w.Code)
	}
	ownerIs(t, e, p.ID, binh.user.ID)
	ownerIs(t, e, trashed.ID, binh.user.ID)
}

func TestHandoverNeedsASignedInMemberAndTheFormToken(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@x.com")
	e.login(t, "binh@x.com")
	p := an.create("Kế hoạch")
	v := url.Values{"page": {p.ID}, "email": {"binh@x.com"}, "keep": {"edit"}}
	an.confirmHandover("/handover", v)
	if w := an.do(http.MethodPost, "/handover", strings.NewReader(url.Values{"page": {p.ID}, "email": v["email"], "keep": v["keep"], "confirm": v["confirm"]}.Encode()), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("without the form token: %d", w.Code)
	}
	if _, err := e.db.Exec(`INSERT INTO page_guests(page_id, email, role, invited_by, created_at, expires_at) VALUES (?, 'g@y.com', 'edit', ?, 1, 9999999999)`, p.ID, an.user.ID); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "g@y.com")
	if w := guest.get("/handover"); w.Code != http.StatusNotFound {
		t.Errorf("a guest opens the form: %d", w.Code)
	}
	if w := guest.form("/handover", v); w.Code == http.StatusSeeOther && w.Header().Get("Location") == "/activity" {
		t.Error("a guest handed a page over")
	}
	key, _, err := e.keys.Create(context.Background(), an.user.ID, "k")
	if err != nil {
		t.Fatal(err)
	}
	an.sess = key
	if w := an.form("/handover", v); w.Code == http.StatusSeeOther && w.Header().Get("Location") == "/activity" {
		t.Error("an API key handed a page over")
	}
	ownerIs(t, e, p.ID, an.user.ID)
}
