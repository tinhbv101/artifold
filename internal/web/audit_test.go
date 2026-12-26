package web

import (
	"archive/zip"
	"bytes"
	"context"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestAdminAuditLog(t *testing.T) {
	e := newTestEnv(t)
	admin, user := e.login(t, "admin@example.com"), e.login(t, "user@x.com")
	p := user.create("Trang A")
	if err := e.ps.Rename(context.Background(), user.user, p.ID, "Trang B"); err != nil {
		t.Fatal(err)
	}
	admin.form("/admin/whitelist", url.Values{"email": {"new@x.com"}})

	if code := user.get("/admin/audit").Code; code != http.StatusNotFound {
		t.Fatalf("non-admin = %d", code)
	}
	body := admin.get("/admin/audit").Body.String()
	for _, want := range []string{"Nhật ký", "Tạo trang", "Đổi tên", "Thêm thành viên", "user@x.com", "new@x.com"} {
		if !strings.Contains(body, want) {
			t.Errorf("admin log misses %q", want)
		}
	}
	filtered := admin.get("/admin/audit?action=rename&user=user@x.com&page=" + p.ID + "&from=2000-01-01&to=2999-01-01").Body.String()
	if !strings.Contains(filtered, "Đổi tên") || strings.Contains(filtered, `data-action="create"`) || strings.Contains(filtered, "new@x.com") {
		t.Fatalf("filtered log:\n%s", filtered)
	}
	if w := admin.get("/admin/audit?from=bad"); w.Code != http.StatusBadRequest {
		t.Fatalf("bad date = %d", w.Code)
	}
}

func TestAuditReadsAsSentences(t *testing.T) {
	e := newTestEnv(t)
	admin, user := e.login(t, "admin@example.com"), e.login(t, "user@x.com")
	e.login(t, "ann@x.com")
	seen, hidden := user.create("Trang chung"), user.create("Trang kín")
	ctx := context.Background()
	if err := e.ps.SetShare(ctx, user.user, seen.ID, "admin@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, user.user, hidden.ID, "ann@x.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	body := admin.get("/admin/audit?action=share").Body.String()
	for _, want := range []string{">Trang chung</a>", "trang " + hidden.ID[:8], "Email: ann@x.com", "Quyền: Được sửa", "Quyền: Được xem"} {
		if !strings.Contains(body, want) {
			t.Errorf("log lacks %q", want)
		}
	}
	for _, bad := range []string{"Trang kín", "{&#34;", `"role"`} {
		if strings.Contains(body, bad) {
			t.Errorf("log shows %q", bad)
		}
	}
	for _, id := range []string{seen.ID, hidden.ID} {
		if _, err := e.ps.AddAttachment(ctx, user.user, id, "tep-"+id[:8]+".txt", strings.NewReader("x")); err != nil {
			t.Fatal(err)
		}
	}
	all := admin.get("/admin/audit").Body.String()
	for _, bad := range []string{"Trang kín", "tep-" + hidden.ID[:8]} {
		if strings.Contains(all, bad) {
			t.Errorf("the log shows %q of a page the administrator cannot open", bad)
		}
	}
	if !strings.Contains(all, "tep-"+seen.ID[:8]) {
		t.Error("the log hides the file name of a page the administrator can open")
	}
	if own := user.get("/a/" + hidden.ID + "/audit").Body.String(); !strings.Contains(own, "tep-"+hidden.ID[:8]) {
		t.Error("the owner no longer sees the file name")
	}
	if got := auditFacts("vi", `{"b":"x","a":[1,2],"on":true}`); strings.Join(got, "|") != "a: 1, 2|b: x|Bật: có" {
		t.Errorf("facts = %v", got)
	}
}

func TestEveryRecordedAuditFactHasALabel(t *testing.T) {
	call, key := regexp.MustCompile(`(?i)\baudit\w*\(.*map\[string\]any\{.*`), regexp.MustCompile(`"([a-z_]+)":`)
	seen := 0
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		src, err := os.ReadFile(path)
		for _, line := range call.FindAllString(string(src), -1) {
			for _, m := range key.FindAllStringSubmatch(line, -1) {
				seen++
				if factKeys[m[1]] == "" {
					t.Errorf("%s records %q, which has no label", path, m[1])
				}
			}
		}
		return err
	})
	if err != nil || seen < 50 {
		t.Fatalf("found %d recorded facts, %v", seen, err)
	}
	if got := strings.Join(auditFacts("vi", `{"decision":"changes","expires_at":1766534400,"group":0,"to":"0190c1de-aaaa-4bbb-8ccc-0123456789ab"}`), "|"); got != "Kết quả: cần sửa|Hết hạn: "+time.Unix(1766534400, 0).Format(dayLayouts["vi"])+"|Đến: trang 0190c1de" {
		t.Error(got)
	}
}

func TestAuditShowsTheOpeningHour(t *testing.T) {
	at := time.Date(2027, 1, 31, 2, 30, 0, 0, time.UTC)
	got := strings.Join(auditFacts("vi", `{"opens_at":"`+at.Format(time.RFC3339)+`"}`), "|")
	if want := "Mở lúc: " + at.In(time.Local).Format("15:04 02/01/2006"); got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

func TestPageAuditOwnerOnly(t *testing.T) {
	e := newTestEnv(t)
	owner, editor, stranger := e.login(t, "owner@x.com"), e.login(t, "ed@x.com"), e.login(t, "s@x.com")
	p := owner.create("Trang")
	if err := e.ps.SetShare(context.Background(), owner.user, p.ID, "ed@x.com", pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	w := owner.get("/a/" + p.ID + "/audit")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Hoạt động của trang") || !strings.Contains(w.Body.String(), "Chia sẻ") {
		t.Fatalf("owner: %d %s", w.Code, w.Body)
	}
	if !strings.Contains(owner.get("/a/"+p.ID).Body.String(), `href="/a/`+p.ID+`/audit"`) {
		t.Fatal("page menu misses the activity link")
	}
	if strings.Contains(editor.get("/a/"+p.ID).Body.String(), `/audit"`) {
		t.Fatal("editor sees the activity link")
	}
	if code := editor.get("/a/" + p.ID + "/audit").Code; code != http.StatusForbidden {
		t.Fatalf("editor = %d", code)
	}
	if code := stranger.get("/a/" + p.ID + "/audit").Code; code != http.StatusNotFound {
		t.Fatalf("stranger = %d", code)
	}
}

func TestExportAllZip(t *testing.T) {
	e := newTestEnv(t)
	u, other := e.login(t, "u@x.com"), e.login(t, "o@x.com")
	mine := u.create("Của tôi")
	theirs := other.create("Của người khác")
	board, err := e.ps.Create(context.Background(), u.user, "Bảng", []pages.File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil || board.LiveKind == "" {
		t.Fatalf("board: %+v %v", board, err)
	}
	sheet := u.createSheet("Bảng tính")
	if w := u.get("/export/pages.zip"); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET export = %d, want 405", w.Code)
	}
	if w := u.do(http.MethodPost, "/export/pages.zip", nil, "", false); w.Code != http.StatusForbidden {
		t.Fatalf("POST export without CSRF = %d, want 403", w.Code)
	}
	w := u.do(http.MethodPost, "/export/pages.zip", nil, "", true)
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/zip" ||
		!strings.Contains(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("export: %d %v", w.Code, w.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	if !names["pages.json"] || !names[mine.ID+"/index.html"] || names[theirs.ID+"/index.html"] || !names["live/"+board.ID+".json"] {
		t.Fatalf("entries = %v", names)
	}
	var written int
	if err := e.db.QueryRow(`SELECT count(*) FROM live_records WHERE page_id IN (?, ?)`, board.ID, sheet.ID).Scan(&written); err != nil || written != 0 {
		t.Fatalf("export seeded a never-opened live page: %d records, %v", written, err)
	}
	if !names["live/"+sheet.ID+".json"] {
		t.Fatal("never-opened sheet missing from the export")
	}
	if w := u.do(http.MethodPost, "/export/pages.zip", nil, "", true); w.Code != http.StatusTooManyRequests {
		t.Fatalf("second export = %d", w.Code)
	}
	if !strings.Contains(e.adminAudit(t), "Tải tất cả trang") {
		t.Fatal("export not audited")
	}
}

func (e testEnv) adminAudit(t *testing.T) string {
	return e.login(t, "admin@example.com").get("/admin/audit").Body.String()
}

func TestStatusShowsStorageAndBackup(t *testing.T) {
	e := newTestEnv(t)
	admin, u := e.login(t, "admin@example.com"), e.login(t, "u@x.com")
	u.create("Trang")
	body := admin.get("/admin/status").Body.String()
	for _, want := range []string{"Dung lượng theo người dùng", "u@x.com", "Sao lưu", "Chưa có bản sao lưu"} {
		if !strings.Contains(body, want) {
			t.Errorf("status misses %q", want)
		}
	}
	if err := e.store.SetLang(context.Background(), admin.user.ID, "en"); err != nil {
		t.Fatal(err)
	}
	if body := admin.get("/admin/status").Body.String(); !strings.Contains(body, `Chrome</dt><dd class="font-medium">Working<`) {
		t.Error("the English page does not say that Chrome is working")
	}
}
