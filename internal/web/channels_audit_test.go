package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/channels"
	"teampages/internal/notion"
)

func TestChannelChangesAudited(t *testing.T) {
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
	al := audit.New(e.db, time.Now)
	e.srv = NewServer(Deps{Cfg: testCfg, Auth: e.store, Google: g, Pages: e.ps, Notify: e.notes, Monitor: e.mon, Channels: ch, Audit: al})
	admin := e.login(t, "admin@example.com")
	const secret = "secretpartXYZW"
	if w := admin.form("/admin/channels", url.Values{"kind": {"slack"}, "name": {"Kênh chung"}, "webhook_url": {"https://hooks.slack.com/services/T000/B000/" + secret}}); w.Code != http.StatusSeeOther {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	list, _ := ch.List(context.Background())
	id := list[0].ID
	admin.form("/admin/channels/"+strconv.FormatInt(id, 10)+"/test", url.Values{})
	if w := admin.form("/admin/channels/"+strconv.FormatInt(id, 10)+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", w.Code)
	}
	entries, err := al.List(context.Background(), audit.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, en := range entries {
		actions = append(actions, en.Action)
		raw, _ := json.Marshal(en)
		if strings.Contains(string(raw), secret) {
			t.Errorf("audit entry leaks the secret: %s", raw)
		}
	}
	want := []string{audit.ActionChannelDelete, audit.ActionChannelTest, audit.ActionChannelAdd}
	if strings.Join(actions, ",") != strings.Join(want, ",") {
		t.Errorf("actions = %v, want %v", actions, want)
	}
	for _, a := range want {
		if audit.Label(a) == a {
			t.Errorf("no label for %s", a)
		}
	}
	if audit.Label("public_link_options") == "public_link_options" {
		t.Error("no label for public_link_options")
	}
}
