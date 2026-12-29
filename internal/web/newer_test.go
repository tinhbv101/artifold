package web

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func TestAnOpenHTMLPageLearnsOfANewerVersion(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@x.com")
	p := an.create("Trang tay")
	tok, err := e.ps.EnablePublicLink(context.Background(), an.user, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	visitor := client{t: t, srv: e.srv}
	long := `data-refresh-ms="` + strconv.FormatInt((testCfg.ContentTokenTTL+content.LateFiles).Milliseconds()-60000, 10) + `"`
	latest := func(c client, path string) int {
		var got struct{ Version int }
		if err := json.Unmarshal(c.get(path).Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		return got.Version
	}
	for path, c := range map[string]client{"/a/" + p.ID: an, "/p/" + tok: visitor} {
		if body := c.get(path).Body.String(); !strings.Contains(body, long+` data-shown-version="1"`) || !strings.Contains(body, "phiên bản mới") {
			t.Errorf("%s does not say which version it shows", path)
		}
		if got := latest(c, path+"/frame-url"); got != 1 {
			t.Errorf("%s newest = %d", path, got)
		}
	}
	if _, err := e.ps.NewVersion(context.Background(), an.user, p.ID, 1, []pages.File{{Path: "index.html", Data: []byte("hai")}}, nil); err != nil {
		t.Fatal(err)
	}
	if a, b := latest(an, "/a/"+p.ID+"/frame-url?own=1"), latest(visitor, "/p/"+tok+"/frame-url?own=1"); a != 2 || b != 2 {
		t.Errorf("newest after an update = %d %d", a, b)
	}
	if body := an.get("/a/" + p.ID + "?v=1").Body.String(); strings.Contains(body, "data-shown-version") {
		t.Error("an old version looks for newer ones")
	}
	if _, err := e.db.Exec(`INSERT INTO page_data_sources(page_id, name, data_source_id, title, properties, created_at) VALUES (?, 'ban', 'x', 'Bán', '[]', 1)`, p.ID); err != nil {
		t.Fatal(err)
	}
	short := `data-refresh-ms="` + strconv.FormatInt(testCfg.ContentTokenTTL.Milliseconds()-60000, 10) + `"`
	for path, c := range map[string]client{"/a/" + p.ID: an, "/p/" + tok: visitor} {
		if body := c.get(path).Body.String(); !strings.Contains(body, short) || strings.Contains(body, "data-shown-version") {
			t.Errorf("%s with live data does not load again as before", path)
		}
	}
}
