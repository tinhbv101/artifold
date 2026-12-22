package api

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/pages"
)

type attachmentBody struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	Size        int64  `json:"size"`
	ContentType string `json:"content_type"`
	Uploader    string `json:"uploader"`
	CanDelete   bool   `json:"can_delete"`
	URL         string `json:"url"`
}

func TestAttachmentRoutes(t *testing.T) {
	e := newEnv(t)
	alice, bob, eve := e.signIn("alice@example.test"), e.signIn("bob@example.test"), e.signIn("eve@example.test")
	p := alice.createPage("Trang")
	ctx := context.Background()
	owner, err := e.store.UserByID(ctx, alice.id)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, owner, p.ID, "bob@example.test", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	base := "/api/v1/pages/" + p.ID + "/attachments"
	a := decode[attachmentBody](t, alice.upload(base, nil, "file", map[string]string{"báo cáo.pdf": "%PDF-1.4\n%%EOF\n"}), http.StatusCreated)
	if a.Name != "báo cáo.pdf" || a.ContentType != "application/pdf" || a.Size != 15 || !a.CanDelete {
		t.Fatalf("created = %+v", a)
	}
	bad := decode[errBody](t, alice.upload(base, nil, "file", map[string]string{"x.svg": "<svg onload=alert(1)>"}), http.StatusBadRequest)
	if !strings.Contains(bad.Error, "chỉ nhận") {
		t.Errorf("svg upload error = %q", bad.Error)
	}
	decode[errBody](t, bob.upload(base, nil, "file", map[string]string{"x.pdf": "%PDF-1.4\n"}), http.StatusForbidden)
	list := decode[struct {
		Attachments []attachmentBody `json:"attachments"`
	}](t, bob.do(http.MethodGet, base, nil), http.StatusOK)
	if len(list.Attachments) != 1 || list.Attachments[0].CanDelete || !strings.Contains(list.Attachments[0].URL, "/_att/") {
		t.Fatalf("bob list = %+v", list)
	}
	decode[errBody](t, eve.do(http.MethodGet, base, nil), http.StatusNotFound)
	decode[errBody](t, bob.do(http.MethodDelete, base+"/"+jsonID(a.ID), nil), http.StatusForbidden)
	decode[struct{}](t, alice.do(http.MethodDelete, base+"/"+jsonID(a.ID), nil), http.StatusNoContent)
	decode[errBody](t, alice.do(http.MethodDelete, base+"/"+jsonID(a.ID), nil), http.StatusNotFound)
}
