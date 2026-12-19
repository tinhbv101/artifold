package mcpserver

import (
	"strings"
	"testing"
)

func TestMCP_Sites(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	_, otherKey := e.user(t, "b@example.com")
	cs, other := e.session(t, key), e.session(t, otherKey)
	var p1, p2, theirs PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "Giới thiệu", Files: site("x")}, &p1)
	mustCall(t, cs, "publish", PublishIn{Title: "Quy trình", Files: site("y")}, &p2)
	mustCall(t, other, "publish", PublishIn{Title: "Của B", Files: site("z")}, &theirs)

	slug, title, on := "so-tay", "Sổ tay", true
	var s SiteOut
	mustCall(t, cs, "site_write", SiteWriteIn{Slug: &slug, Title: &title, Published: &on,
		Nav: &[]SiteNavIn{{PageID: p1.ID, Label: "Bắt đầu", Children: []SiteChildIn{{PageID: p2.ID}}}}}, &s)
	if s.ID == 0 || !s.Published || !strings.HasSuffix(s.URL, "/s/so-tay/") || len(s.Nav) != 1 || len(s.Nav[0].Children) != 1 || s.Nav[0].Title != "Giới thiệu" {
		t.Fatalf("site = %+v", s)
	}
	if msg := call(t, cs, "site_write", SiteWriteIn{ID: s.ID, Nav: &[]SiteNavIn{{PageID: theirs.ID}}}, nil); msg == "" {
		t.Error("added another member's page")
	}
	if msg := call(t, other, "site_write", SiteWriteIn{ID: s.ID, Title: &title}, nil); msg == "" {
		t.Error("another member changed the site")
	}
	off := false
	mustCall(t, cs, "site_write", SiteWriteIn{ID: s.ID, Published: &off}, &s)
	if s.Published || len(s.Nav) != 1 {
		t.Fatalf("unpublished = %+v", s)
	}
	var list SiteListOut
	mustCall(t, cs, "site_list", struct{}{}, &list)
	if len(list.Sites) != 1 || list.Sites[0].ID != s.ID {
		t.Fatalf("list = %+v", list)
	}
	mustCall(t, other, "site_list", struct{}{}, &list)
	if len(list.Sites) != 0 {
		t.Errorf("other sees %+v", list)
	}
}
