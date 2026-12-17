package mcpserver

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestMCP_RestoreAndTrashList(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	mustCall(t, cs, "delete", DeleteIn{ID: pub.ID}, nil)
	var trash ListOut
	mustCall(t, cs, "list", ListIn{Trash: true}, &trash)
	if len(trash.Pages) != 1 || trash.Pages[0].ID != pub.ID {
		t.Fatalf("trash = %+v", trash.Pages)
	}
	mustCall(t, cs, "restore", IDIn{ID: pub.ID}, nil)
	var list ListOut
	mustCall(t, cs, "list", ListIn{}, &list)
	if len(list.Pages) != 1 || list.Pages[0].ID != pub.ID {
		t.Errorf("after restore = %+v", list.Pages)
	}
}

func TestMCP_RenameVersionsPin(t *testing.T) {
	e := newEnv(t)
	owner, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("v1")}, &pub)
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: site("v2")}, nil)
	mustCall(t, cs, "rename", RenameIn{ID: pub.ID, Title: "Mới"}, nil)
	var vs VersionsOut
	mustCall(t, cs, "versions", IDIn{ID: pub.ID}, &vs)
	if len(vs.Versions) != 2 || vs.Versions[0].Version != 2 || vs.Versions[0].Author != "a@example.com" {
		t.Fatalf("versions = %+v", vs)
	}
	var rv RestoreVersionOut
	mustCall(t, cs, "restore_version", RestoreVersionIn{ID: pub.ID, Version: 1}, &rv)
	var read ReadOut
	mustCall(t, cs, "read", ReadIn{ID: pub.ID}, &read)
	if rv.Version != 3 || read.Files[0].Content != "v1" {
		t.Errorf("restore_version = %+v, read = %+v", rv, read)
	}
	mustCall(t, cs, "pin", PinIn{ID: pub.ID, Pinned: true}, nil)
	p, err := e.pages.Get(context.Background(), owner, pub.ID)
	if err != nil || !p.Pinned || p.Title != "Mới" {
		t.Errorf("rename/pin: %+v %v", p, err)
	}
}

func TestMCP_Comments(t *testing.T) {
	e := newEnv(t)
	_, key := e.user(t, "a@example.com")
	cs := e.session(t, key)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	var c CommentOut
	mustCall(t, cs, "comment", CommentIn{ID: pub.ID, Body: "Xem giúp"}, &c)
	var list CommentsOut
	mustCall(t, cs, "comments", IDIn{ID: pub.ID}, &list)
	if len(list.Comments) != 1 || list.Comments[0].Body != "Xem giúp" || list.Comments[0].ID != c.ID {
		t.Fatalf("comments = %+v", list)
	}
	mustCall(t, cs, "delete_comment", DeleteCommentIn{ID: pub.ID, CommentID: c.ID}, nil)
	mustCall(t, cs, "comments", IDIn{ID: pub.ID}, &list)
	if len(list.Comments) != 0 {
		t.Errorf("after delete = %+v", list)
	}
}

func TestMCP_Sharing(t *testing.T) {
	e := newEnv(t)
	_, oKey := e.user(t, "a@example.com")
	_, bKey := e.user(t, "b@example.com")
	cs := e.session(t, oKey)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	mustCall(t, cs, "share", ShareIn{ID: pub.ID, Email: "b@example.com", Role: "edit"}, nil)
	mustCall(t, cs, "team_access", RoleIn{ID: pub.ID, Role: "view"}, nil)
	var link PublicLinkOut
	mustCall(t, cs, "public_link", PublicLinkIn{ID: pub.ID, Enabled: true}, &link)
	if !strings.HasPrefix(link.PublicURL, appOrigin+"/p/") {
		t.Errorf("public url = %q", link.PublicURL)
	}
	var s SharingOut
	mustCall(t, cs, "sharing", IDIn{ID: pub.ID}, &s)
	if len(s.Shares) != 1 || s.Shares[0].Role != "edit" || s.TeamRole != "view" || s.PublicURL != link.PublicURL {
		t.Fatalf("sharing = %+v", s)
	}
	if msg := call(t, e.session(t, bKey), "share", ShareIn{ID: pub.ID, Email: "c@example.com", Role: "view"}, nil); !strings.Contains(msg, "only the page owner") {
		t.Errorf("non-owner share = %q", msg)
	}
	mustCall(t, cs, "share", ShareIn{ID: pub.ID, Email: "b@example.com", Role: "none"}, nil)
	mustCall(t, cs, "team_access", RoleIn{ID: pub.ID, Role: "none"}, nil)
	var off PublicLinkOut
	mustCall(t, cs, "public_link", PublicLinkIn{ID: pub.ID, Enabled: false}, &off)
	var after SharingOut
	mustCall(t, cs, "sharing", IDIn{ID: pub.ID}, &after)
	if len(after.Shares) != 0 || after.TeamRole != "none" || after.PublicURL != "" || off.PublicURL != "" {
		t.Errorf("after unshare = %+v, link %+v", after, off)
	}
	if msg := call(t, cs, "share", ShareIn{ID: pub.ID, Email: "b@example.com", Role: "owner"}, nil); msg == "" {
		t.Error("bad role accepted")
	}
}

func TestMCP_Notifications(t *testing.T) {
	e := newEnv(t)
	_, oKey := e.user(t, "a@example.com")
	b, bKey := e.user(t, "b@example.com")
	cs := e.session(t, oKey)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("x")}, &pub)
	mustCall(t, cs, "share", ShareIn{ID: pub.ID, Email: "b@example.com", Role: "view"}, nil)
	e.note(t, b.ID, pub.ID)
	bs := e.session(t, bKey)
	var n NotificationsOut
	mustCall(t, bs, "notifications", NotificationsIn{}, &n)
	if n.Unread != 1 || len(n.Items) != 1 || n.Items[0].PageTitle != "T" || n.Items[0].Read {
		t.Fatalf("notifications = %+v", n)
	}
	var r MarkReadOut
	mustCall(t, bs, "mark_read", MarkReadIn{}, &r)
	if r.Unread != 1 {
		t.Errorf("empty mark_read left unread = %d, want 1", r.Unread)
	}
	mustCall(t, bs, "mark_read", MarkReadIn{PageID: "other"}, &r)
	if r.Unread != 1 {
		t.Errorf("mark_read of another page left unread = %d, want 1", r.Unread)
	}
	mustCall(t, bs, "mark_read", MarkReadIn{PageID: pub.ID}, &r)
	if r.Unread != 0 {
		t.Errorf("unread after mark_read page_id = %d", r.Unread)
	}
	e.note(t, b.ID, pub.ID)
	mustCall(t, bs, "mark_read", MarkReadIn{All: true}, &r)
	if r.Unread != 0 {
		t.Errorf("unread after mark_read = %d", r.Unread)
	}
}

func TestMCP_ManageRefusals(t *testing.T) {
	e := newEnv(t)
	owner, oKey := e.user(t, "a@example.com")
	_, vKey := e.user(t, "viewer@example.com")
	_, xKey := e.user(t, "stranger@example.com")
	cs := e.session(t, oKey)
	var pub PublishOut
	mustCall(t, cs, "publish", PublishIn{Title: "T", Files: site("v1")}, &pub)
	mustCall(t, cs, "update", UpdateIn{ID: pub.ID, BaseVersion: 1, Files: site("v2")}, nil)
	if err := e.pages.SetShare(context.Background(), owner, pub.ID, "viewer@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	var c CommentOut
	mustCall(t, cs, "comment", CommentIn{ID: pub.ID, Body: "của chủ"}, &c)
	vs := e.session(t, vKey)
	for _, tc := range []struct {
		tool string
		args any
		want string
	}{
		{"rename", RenameIn{ID: pub.ID, Title: "X"}, "edit access"},
		{"restore_version", RestoreVersionIn{ID: pub.ID, Version: 1}, "edit access"},
		{"sharing", IDIn{ID: pub.ID}, "only the page owner"},
		{"team_access", RoleIn{ID: pub.ID, Role: "edit"}, "only the page owner"},
		{"public_link", PublicLinkIn{ID: pub.ID, Enabled: true}, "only the page owner"},
		{"restore", IDIn{ID: pub.ID}, "only the page owner"},
		{"delete_comment", DeleteCommentIn{ID: pub.ID, CommentID: c.ID}, "not found"},
	} {
		if msg := call(t, vs, tc.tool, tc.args, nil); !strings.Contains(msg, tc.want) {
			t.Errorf("viewer %s = %q, want %q", tc.tool, msg, tc.want)
		}
	}
	if msg := call(t, e.session(t, xKey), "comments", IDIn{ID: pub.ID}, nil); msg != "not found" {
		t.Errorf("stranger comments = %q", msg)
	}
}
