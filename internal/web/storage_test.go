package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
)

func TestAdminStorage(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, owner := e.login(t, "admin@example.com"), e.login(t, "owner@x.com")
	owner.create("Trang")
	if w := owner.get("/admin/storage"); w.Code != http.StatusNotFound {
		t.Errorf("non-admin storage page: %d", w.Code)
	}
	if w := owner.form("/admin/storage/trash", url.Values{"days": {"3"}}); w.Code != http.StatusNotFound {
		t.Errorf("non-admin trash days: %d", w.Code)
	}
	body := admin.get("/admin/storage").Body.String()
	if !strings.Contains(body, "owner@x.com") || !strings.Contains(body, "Không giới hạn") {
		t.Fatalf("storage page: %s", body)
	}
	if !strings.Contains(admin.get("/admin/whitelist").Body.String(), `href="/admin/storage"`) {
		t.Error("admin menu has no storage link")
	}
	if w := admin.form("/admin/storage/trash", url.Values{"days": {"7"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("set trash days: %d %s", w.Code, w.Body)
	}
	if d, _ := e.ps.TrashDays(ctx); d != 7 {
		t.Errorf("TrashDays = %d", d)
	}
	uid := strconv.FormatInt(owner.user.ID, 10)
	if w := admin.form("/admin/storage/quota", url.Values{"user": {uid}, "mb": {"abc"}}); w.Code != http.StatusBadRequest {
		t.Errorf("bad quota: %d", w.Code)
	}
	if w := admin.form("/admin/storage/quota", url.Values{"user": {uid}, "mb": {"5"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("set quota: %d %s", w.Code, w.Body)
	}
	if q, _ := e.ps.Quota(ctx, owner.user.ID); q != 5<<20 {
		t.Errorf("quota = %d", q)
	}
	settings := owner.get("/keys").Body.String()
	if !strings.Contains(settings, "Dung lượng") || !strings.Contains(settings, "5.0 MB") {
		t.Errorf("settings usage missing: %s", settings)
	}
}

func TestWorkspaceRetentionForm(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin := e.login(t, "admin@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin.user, "Dự án")
	if err != nil {
		t.Fatal(err)
	}
	base := "/admin/workspaces/" + strconv.FormatInt(ws.ID, 10) + "/retention"
	if w := admin.form(base, url.Values{"days": {"90"}, "grace": {"14"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("set retention: %d %s", w.Code, w.Body)
	}
	if pol, _ := e.ps.Retentions(ctx); pol[ws.ID].Days != 90 || pol[ws.ID].GraceDays != 14 {
		t.Errorf("Retentions = %v", pol)
	}
	if body := admin.get("/admin/workspaces").Body.String(); !strings.Contains(body, `value="90"`) || !strings.Contains(body, `value="14"`) {
		t.Errorf("workspaces page lacks the policy")
	}
	if w := admin.form(base, url.Values{"days": {"0"}, "grace": {"0"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("turn off: %d %s", w.Code, w.Body)
	}
	if pol, _ := e.ps.Retentions(ctx); len(pol) != 0 {
		t.Errorf("policy still on: %v", pol)
	}
}
