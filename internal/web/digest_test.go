package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/digest"
	"teampages/internal/livedata"
	"teampages/internal/notion"
)

type nopSender struct{}

func (nopSender) Send(context.Context, string, []byte) error { return nil }

func newDigestEnv(t *testing.T, enabled bool) (testEnv, *digest.Service) {
	t.Helper()
	e := newTestEnv(t)
	opts := digest.Options{DB: e.db, Key: testCfg.SigningKey}
	if enabled {
		opts.Sender = nopSender{}
	}
	ds := digest.New(opts)
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := notion.NewSealer(testCfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	data := livedata.NewService(e.db, e.ps, &notion.Client{BaseURL: fakeNotion(t)}, sealer, time.Now)
	e.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Keys: e.keys, Pages: e.ps, Data: data, Notify: e.notes, Digest: ds})
	return e, ds
}

func TestDigestSettings(t *testing.T) {
	e, ds := newDigestEnv(t, true)
	c := e.login(t, "an@example.test")
	body := c.get("/keys").Body.String()
	for _, want := range []string{"Email tóm tắt", `name="freq"`, `value="daily"`, `value="weekly"`, `action="/settings/digest"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("settings page lacks %q", want)
		}
	}
	if w := c.form("/settings/digest", url.Values{"freq": {"weekly"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	if f, _ := ds.Freq(context.Background(), c.user.ID); f != digest.Weekly {
		t.Fatalf("freq = %q", f)
	}
	if !strings.Contains(c.get("/keys").Body.String(), `value="weekly" selected`) {
		t.Error("saved frequency not selected")
	}
	if w := c.form("/settings/digest", url.Values{"freq": {"hourly"}}); w.Code != http.StatusBadRequest {
		t.Errorf("bad freq = %d", w.Code)
	}
	if w := c.do(http.MethodPost, "/settings/digest", strings.NewReader("freq=off"), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("no csrf = %d", w.Code)
	}
}

func TestDigestSettingsWhenSMTPOff(t *testing.T) {
	e, _ := newDigestEnv(t, false)
	c := e.login(t, "an@example.test")
	body := c.get("/keys").Body.String()
	if !strings.Contains(body, "Email tóm tắt") || !strings.Contains(body, "chưa được cấu hình") || strings.Contains(body, `name="freq"`) {
		t.Fatalf("settings page:\n%s", body)
	}
}

func anonPost(srv http.Handler, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	r.Host = "localhost:8080"
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

func TestDigestUnsubscribe(t *testing.T) {
	e, ds := newDigestEnv(t, false)
	c := e.login(t, "an@example.test")
	ctx := context.Background()
	if err := ds.SetFreq(ctx, c.user.ID, digest.Daily, time.Now()); err != nil {
		t.Fatal(err)
	}
	path := "/digest/unsubscribe/" + digest.UnsubscribeToken(testCfg.SigningKey, c.user.ID, time.Now())
	w := anonGet(e.srv, path)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Huỷ đăng ký") || !strings.Contains(w.Body.String(), `method="post"`) {
		t.Fatalf("confirm page = %d\n%s", w.Code, w.Body)
	}
	if f, _ := ds.Freq(ctx, c.user.ID); f != digest.Daily {
		t.Fatal("GET changed the setting")
	}
	if w := anonPost(e.srv, "/digest/unsubscribe/1.99999999999.forged", "List-Unsubscribe=One-Click"); w.Code != http.StatusBadRequest {
		t.Errorf("forged token = %d", w.Code)
	}
	if w := anonGet(e.srv, "/digest/unsubscribe/1.99999999999.forged"); w.Code != http.StatusBadRequest {
		t.Errorf("forged token page = %d", w.Code)
	}
	if f, _ := ds.Freq(ctx, c.user.ID); f != digest.Daily {
		t.Fatal("forged token changed the setting")
	}
	if w := anonPost(e.srv, path, "List-Unsubscribe=One-Click"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Đã huỷ") {
		t.Fatalf("one-click = %d\n%s", w.Code, w.Body)
	}
	if f, _ := ds.Freq(ctx, c.user.ID); f != digest.Off {
		t.Fatalf("freq after unsubscribe = %q", f)
	}
}
