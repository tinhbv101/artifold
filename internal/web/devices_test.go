package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"teampages/internal/archive"
	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func (e testEnv) sessionID(t *testing.T, c client) int64 {
	t.Helper()
	u, err := e.store.SessionUser(context.Background(), c.sess)
	if err != nil {
		t.Fatal(err)
	}
	return u.Session
}

func (e testEnv) again(t *testing.T, c client) client {
	t.Helper()
	sess, err := e.store.CreateSession(context.Background(), c.user.ID)
	if err != nil {
		t.Fatal(err)
	}
	c.t, c.sess = t, sess
	return c
}

func (c client) signedIn() bool { return c.get("/keys").Code == http.StatusOK }

func endPath(id int64) string { return fmt.Sprintf("/settings/devices/%d/end", id) }

func TestDevicesPageListsOnlyYourSessions(t *testing.T) {
	e := newTestEnv(t)
	ann, bob := e.login(t, "ann@x.com"), e.login(t, "bob@x.com")
	other := e.again(t, ann)
	if _, err := e.db.Exec(`UPDATE sessions SET method = 'google', client = 'Firefox', system = 'Windows', network = '203.0.113.0/24' WHERE id = ?`, e.sessionID(t, other)); err != nil {
		t.Fatal(err)
	}
	w := ann.get("/settings/devices")
	body := w.Body.String()
	for _, want := range []string{"Firefox trên Windows", "bằng: Google", "203.0.113.0/24", "Thiết bị không rõ", "mạng: không rõ", "Thiết bị này", `href="/keys"`,
		"không ảnh hưởng đến khoá API", endPath(e.sessionID(t, other)), `action="/logout"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	for _, no := range []string{endPath(e.sessionID(t, ann)), endPath(e.sessionID(t, bob)), other.sess, ann.sess} {
		if strings.Contains(body, no) {
			t.Errorf("page shows %q", no)
		}
	}
	if body := bob.get("/settings/devices").Body.String(); strings.Contains(body, "Firefox") || strings.Contains(body, "Kết thúc mọi phiên khác") {
		t.Error("bob sees ann's session")
	}
	if !strings.Contains(ann.get("/keys").Body.String(), `href="/settings/devices"`) {
		t.Error("the settings page has no link")
	}
}

func TestEndSessionsFromTheDevicesPage(t *testing.T) {
	e := newTestEnv(t)
	ann, bob := e.login(t, "ann@x.com"), e.login(t, "bob@x.com")
	second, third, fourth := e.again(t, ann), e.again(t, ann), e.again(t, ann)
	path := endPath(e.sessionID(t, second))
	if w := ann.do(http.MethodPost, path, strings.NewReader(""), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("without csrf = %d", w.Code)
	}
	for _, p := range []string{endPath(e.sessionID(t, bob)), endPath(999999), "/settings/devices/x/end"} {
		if w := ann.form(p, url.Values{}); w.Code != http.StatusNotFound {
			t.Errorf("%s = %d", p, w.Code)
		}
	}
	if !bob.signedIn() || !second.signedIn() {
		t.Fatal("a refused call ended a session")
	}
	if w := ann.form(path, url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/settings/devices" {
		t.Fatalf("end one = %d", w.Code)
	}
	if second.signedIn() || !third.signedIn() {
		t.Error("ended the wrong session")
	}
	if w := third.form(endPath(e.sessionID(t, third)), url.Values{}); w.Header().Get("Location") != "/login" || !strings.Contains(w.Header().Get("Set-Cookie"), auth.SessionCookie+"=;") {
		t.Errorf("end own = %d %v", w.Code, w.Header())
	}
	if w := ann.form("/settings/devices/end-others", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("end others = %d", w.Code)
	}
	if fourth.signedIn() || !ann.signedIn() || !bob.signedIn() {
		t.Error("end others ended the wrong sessions")
	}
}

func TestAdminEndsAllSessionsOfAMember(t *testing.T) {
	e := newTestEnv(t)
	admin, ann, bob := e.login(t, "admin@example.com"), e.login(t, "ann@x.com"), e.login(t, "bob@x.com")
	if w := bob.form("/admin/sessions/end", url.Values{"email": {"ann@x.com"}}); w.Code == http.StatusSeeOther || !ann.signedIn() {
		t.Fatalf("a member ended them: %d", w.Code)
	}
	if body := admin.get("/admin/whitelist").Body.String(); !strings.Contains(body, "Kết thúc mọi phiên của ann@x.com") || strings.Contains(body, endPath(e.sessionID(t, ann))) {
		t.Error("the member list lacks the button or shows sessions")
	}
	if w := admin.form("/admin/sessions/end", url.Values{"email": {"nobody@x.com"}}); w.Code != http.StatusNotFound {
		t.Errorf("unknown member = %d", w.Code)
	}
	if w := admin.form("/admin/sessions/end", url.Values{"email": {"ann@x.com"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("end all = %d", w.Code)
	}
	if ann.signedIn() || !bob.signedIn() || !admin.signedIn() {
		t.Error("ended the wrong sessions")
	}
	if body := e.adminAudit(t); !strings.Contains(body, "Kết thúc mọi phiên của một thành viên") {
		t.Error("not audited")
	}
}

func TestDevicesAreClosedToGuestsAndKeys(t *testing.T) {
	e := newTestEnv(t)
	owner := e.login(t, "ann@x.com")
	p := owner.create("Trang")
	if _, err := e.db.Exec(`INSERT INTO page_guests(page_id, email, role, invited_by, created_at, expires_at) VALUES (?, 'g@y.com', 'view', ?, 1, 9999999999)`, p.ID, owner.user.ID); err != nil {
		t.Fatal(err)
	}
	if w := e.loginGuest(t, "g@y.com").get("/settings/devices"); w.Code != http.StatusNotFound {
		t.Errorf("guest = %d", w.Code)
	}
	key, _, err := e.keys.Create(context.Background(), owner.user.ID, "k")
	if err != nil {
		t.Fatal(err)
	}
	owner.sess = key
	if w := owner.get("/settings/devices", "Authorization", "Bearer "+key); w.Code == http.StatusOK {
		t.Errorf("API key = %d", w.Code)
	}
}

func TestNewDeviceNoteLinksToTheDevices(t *testing.T) {
	e := newTestEnv(t)
	ann := e.login(t, "ann@x.com")
	e.note(t, ann.user.ID, ann.user.ID, notify.KindNewDevice, "", "Chrome, macOS")
	body := ann.get("/activity").Body.String()
	if !strings.Contains(body, "thiết bị mới (Chrome, macOS)") || !strings.Contains(body, "/settings/devices") {
		t.Error("the note lacks its text or link")
	}
}

func TestDownloadOfAllPagesStopsWithItsSession(t *testing.T) {
	e := newTestEnv(t)
	ann := e.login(t, "ann@x.com")
	other := e.again(t, ann)
	var read []string
	src := archive.ZipSource{
		Pages: func(context.Context, auth.User) ([]pages.Page, error) {
			return []pages.Page{{ID: "p1"}, {ID: "p2"}, {ID: "p3"}}, nil
		},
		Files: func(_ context.Context, _ auth.User, id string, _ int) ([]pages.File, error) {
			read = append(read, id)
			if id == "p2" {
				if w := other.form("/settings/devices/end-others", url.Values{}); w.Code != http.StatusSeeOther {
					t.Errorf("end others = %d", w.Code)
				}
			}
			return []pages.File{{Path: "index.html", Data: []byte(id)}}, nil
		},
		Live: func(context.Context, int64, string, string) ([]live.Record, error) { return nil, nil },
		Attachments: func(context.Context, auth.User, string, func(pages.Attachment, io.Reader) error) error {
			return nil
		},
	}
	e.deps.ZipExport = archive.NewExporter(e.db, src, archive.MaxExportBytes, time.Now)
	ann.srv = NewServer(e.deps)
	ann.do(http.MethodPost, "/export/pages.zip", nil, "", true)
	if got := strings.Join(read, " "); got != "p1 p2" {
		t.Errorf("pages read = %s, want p1 p2", got)
	}
}
