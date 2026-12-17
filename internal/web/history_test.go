package web

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

func (e testEnv) addSnapshot(t *testing.T, pageID, records string) int64 {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write([]byte(records))
	zw.Close()
	res, err := e.db.Exec(`INSERT INTO live_snapshots (page_id, kind, seq, author_id, author_name, reason, records, bytes, data, created_at)
		VALUES (?, (SELECT live_kind FROM pages WHERE id = ?), 1, 0, 'Lan', 'auto', 1, ?, ?, ?)`, pageID, pageID, len(records), buf.Bytes(), time.Now().Add(-time.Hour).Unix())
	if err != nil {
		t.Fatal(err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

var previewSrc = regexp.MustCompile(`<iframe[^>]+src="[^"]+/t/([^/"]+)/`)

func TestLiveHistoryDialog(t *testing.T) {
	e := newTestEnv(t)
	owner, viewer, stranger := e.login(t, "owner@x.com"), e.login(t, "viewer@x.com"), e.login(t, "s@x.com")
	b, plain := owner.createBoard("Sơ đồ"), owner.create("Báo cáo")
	ctx := context.Background()
	if err := e.ps.SetShare(ctx, owner.user, b.ID, viewer.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	sid := e.addSnapshot(t, b.ID, `[{"coll":"elements","id":"a","data":{"type":"text","x":0,"y":0,"text":"a"},"seq":1}]`)
	base := "/a/" + b.ID

	if body := owner.get(base).Body.String(); !strings.Contains(body, `hx-get="`+base+`/history"`) || !strings.Contains(body, "Lịch sử") {
		t.Error("live view has no history button")
	}
	if strings.Contains(owner.get("/a/"+plain.ID).Body.String(), "/history") {
		t.Error("plain page has a history button")
	}

	w := viewer.get(base+"/history", "HX-Request", "true")
	body := w.Body.String()
	if w.Code != http.StatusOK || !strings.Contains(body, "Lịch sử") || !strings.Contains(body, "Lan") ||
		!strings.Contains(body, fmt.Sprintf("%s/history/%d/preview", base, sid)) {
		t.Fatalf("viewer dialog: %d %s", w.Code, body)
	}
	if strings.Contains(body, "/restore") {
		t.Error("viewer sees a restore button")
	}
	restore := fmt.Sprintf("%s/history/%d/restore", base, sid)
	if body := owner.get(base + "/history").Body.String(); !strings.Contains(body, restore) || !strings.Contains(body, "hx-confirm") {
		t.Errorf("owner dialog lacks a confirmed restore:\n%s", body)
	}
	if w := stranger.get(base + "/history"); w.Code != http.StatusNotFound {
		t.Errorf("stranger = %d", w.Code)
	}
	if w := owner.get("/a/" + plain.ID + "/history"); w.Code != http.StatusNotFound {
		t.Errorf("plain page history = %d", w.Code)
	}

	w = viewer.get(fmt.Sprintf("%s/history/%d/preview", base, sid), "HX-Request", "true")
	m := previewSrc.FindStringSubmatch(w.Body.String())
	if w.Code != http.StatusOK || m == nil {
		t.Fatalf("preview: %d %s", w.Code, w.Body.String())
	}
	tok, err := content.Verify(testCfg.SigningKey, m[1], time.Now())
	if err != nil || tok.PageID != b.ID || tok.UserID != viewer.user.ID || tok.Snapshot != sid {
		t.Fatalf("preview token = %+v, %v", tok, err)
	}
	for range 2 {
		viewer.get(fmt.Sprintf("%s/history/%d/preview", base, sid), "HX-Request", "true")
	}
	if w := viewer.get(fmt.Sprintf("%s/history/%d/preview", base, sid), "HX-Request", "true"); w.Code != http.StatusTooManyRequests {
		t.Errorf("preview burst = %d", w.Code)
	}

	if w := viewer.form(restore, url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("viewer restore = %d", w.Code)
	}
	if w := owner.form(restore, url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != base {
		t.Fatalf("owner restore = %d %s", w.Code, w.Header().Get("Location"))
	}
	var data string
	if err := e.db.QueryRow(`SELECT data FROM live_records WHERE page_id = ? AND id = 'a'`, b.ID).Scan(&data); err != nil || !strings.Contains(data, `"text":"a"`) {
		t.Fatalf("restored record = %q, %v", data, err)
	}
	if w := owner.form(restore, url.Values{}); w.Code != http.StatusTooManyRequests {
		t.Errorf("second restore at once = %d", w.Code)
	}
	editor := e.login(t, "editor@x.com")
	if err := e.ps.SetShare(ctx, owner.user, b.ID, editor.user.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	if w := editor.do(http.MethodPost, restore, nil, "", true, "HX-Request", "true"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Lịch sử") {
		t.Errorf("htmx restore = %d %s", w.Code, w.Body.String())
	}
}
