package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/channels"
	"teampages/internal/notion"
)

func newChannelsEnv(t *testing.T) (testEnv, *channels.Service) {
	t.Helper()
	e := newTestEnv(t)
	g, err := auth.NewGoogle(testCfg, e.store)
	if err != nil {
		t.Fatal(err)
	}
	sealer, err := notion.NewSealer(testCfg.SigningKey)
	if err != nil {
		t.Fatal(err)
	}
	ch := channels.New(e.db, sealer, e.ps, e.store, testCfg.AppOrigin, time.Now)
	e.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Pages: e.ps, Notify: e.notes, Monitor: e.mon, Channels: ch})
	return e, ch
}

func TestAdminChannels(t *testing.T) {
	e, ch := newChannelsEnv(t)
	admin, user := e.login(t, "admin@example.com"), e.login(t, "user@x.com")
	ctx := context.Background()
	const hook = "https://hooks.slack.com/services/T000/B000/secretpartXYZW"

	for _, w := range []interface{ Result() *http.Response }{
		user.get("/admin/channels"),
		user.form("/admin/channels", url.Values{"kind": {"slack"}, "name": {"x"}, "webhook_url": {hook}}),
		user.form("/admin/channels/1/delete", url.Values{}),
		user.form("/admin/channels/1/test", url.Values{}),
	} {
		if code := w.Result().StatusCode; code != http.StatusNotFound {
			t.Fatalf("non-admin code = %d", code)
		}
	}
	if list, _ := ch.List(ctx); len(list) != 0 {
		t.Fatal("non-admin added a channel")
	}

	if w := admin.form("/admin/channels", url.Values{"kind": {"slack"}, "name": {"x"}, "webhook_url": {"http://hooks.slack.com/services/T/B/c"}}); w.Code != http.StatusBadRequest {
		t.Fatalf("bad url: %d %s", w.Code, w.Body)
	}
	if w := admin.form("/admin/channels", url.Values{"kind": {"slack"}, "name": {"Kênh chung"}, "webhook_url": {hook}}); w.Code != http.StatusSeeOther {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	if w := admin.form("/admin/channels", url.Values{"kind": {"telegram"}, "name": {"Nhóm TG"},
		"bot_token": {"123456789:AAbbCCddEEffGGhhIIjjKKllMMnnOOppQQrr"}, "chat_id": {"-100123456"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("add telegram: %d %s", w.Code, w.Body)
	}
	body := admin.get("/admin/channels").Body.String()
	if !strings.Contains(body, "Kênh chung") || !strings.Contains(body, "Nhóm TG") || !strings.Contains(body, "Gửi thử") {
		t.Fatalf("page misses channels: %s", body)
	}
	for _, secret := range []string{"secretpart", "T000/B000", "AAbbCCdd", "100123456"} {
		if strings.Contains(body, secret) {
			t.Errorf("page shows secret %q", secret)
		}
	}
	if w := admin.form("/admin/channels/999/test", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("test missing: %d", w.Code)
	}
	list, _ := ch.List(ctx)
	if w := admin.form("/admin/channels/"+strconv.FormatInt(list[0].ID, 10)+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if after, _ := ch.List(ctx); len(after) != 1 {
		t.Fatalf("after delete: %d", len(after))
	}
	if !strings.Contains(admin.get("/admin/status").Body.String(), "Kênh thông báo") {
		t.Error("status page misses the channels counter")
	}
}
