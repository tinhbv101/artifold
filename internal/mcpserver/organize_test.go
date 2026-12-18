package mcpserver

import (
	"reflect"
	"strings"
	"testing"
)

func TestMCP_TagsFoldersMove(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	var p, q PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Plan", Files: site("x")}, &p)
	mustCall(t, a, "publish", PublishIn{Title: "Other", Files: site("y")}, &q)

	var tags TagOut
	mustCall(t, a, "tag", TagIn{ID: p.ID, Tags: []string{"Ops", "#q4"}}, &tags)
	if !reflect.DeepEqual(tags.Tags, []string{"ops", "q4"}) {
		t.Fatalf("tags = %+v", tags)
	}
	if msg := call(t, b, "tag", TagIn{ID: p.ID, Tags: []string{"x"}}, nil); msg != "not found" {
		t.Errorf("stranger tag = %q", msg)
	}

	var made FoldersOut
	mustCall(t, a, "folders", FoldersIn{Action: "create", Name: "Dự án"}, &made)
	if made.Folder == nil || made.Folder.Name != "Dự án" {
		t.Fatalf("create = %+v", made)
	}
	fid := made.Folder.ID
	if msg := call(t, b, "folders", FoldersIn{Action: "delete", ID: fid}, nil); !strings.Contains(msg, "forbidden") {
		t.Errorf("b delete = %q", msg)
	}
	if msg := call(t, a, "folders", FoldersIn{Action: "nope"}, nil); msg == "" {
		t.Error("bad action accepted")
	}
	mustCall(t, a, "move", MoveIn{ID: p.ID, FolderID: fid}, nil)

	var list ListOut
	mustCall(t, a, "list", ListIn{Folder: fid}, &list)
	if len(list.Pages) != 1 || list.Pages[0].ID != p.ID || list.Pages[0].FolderID != fid || !reflect.DeepEqual(list.Pages[0].Tags, []string{"ops", "q4"}) {
		t.Fatalf("folder list = %+v", list.Pages)
	}
	mustCall(t, a, "list", ListIn{Tag: "ops"}, &list)
	if len(list.Pages) != 1 || list.Pages[0].ID != p.ID {
		t.Errorf("tag list = %+v", list.Pages)
	}
	mustCall(t, a, "list", ListIn{Kind: "plain", UpdatedFrom: "2000-01-01"}, &list)
	if len(list.Pages) != 2 {
		t.Errorf("kind list = %+v", list.Pages)
	}
	if msg := call(t, a, "list", ListIn{Kind: "video"}, nil); msg == "" {
		t.Error("bad kind accepted")
	}

	var all FoldersOut
	mustCall(t, b, "folders", FoldersIn{}, &all)
	if len(all.Folders) != 1 || all.Folders[0].CanManage {
		t.Errorf("b folders = %+v", all)
	}
	mustCall(t, a, "folders", FoldersIn{Action: "rename", ID: fid, Name: "Mới"}, nil)
	mustCall(t, a, "folders", FoldersIn{Action: "delete", ID: fid}, nil)
	list = ListOut{}
	mustCall(t, a, "list", ListIn{Query: "plan"}, &list)
	if len(list.Pages) != 1 || list.Pages[0].FolderID != 0 {
		t.Errorf("after folder delete = %+v", list.Pages)
	}
}

func TestMCP_MoveOwnerOnly(t *testing.T) {
	e := newEnv(t)
	owner, keyA := e.user(t, "a@example.com")
	ed, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	var p PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Plan", Files: site("x")}, &p)
	mustCall(t, a, "share", ShareIn{ID: p.ID, Email: ed.Email, Role: "edit"}, nil)
	var made FoldersOut
	mustCall(t, b, "folders", FoldersIn{Action: "create", Name: "B"}, &made)
	if msg := call(t, b, "move", MoveIn{ID: p.ID, FolderID: made.Folder.ID}, nil); !strings.Contains(msg, "owner") {
		t.Errorf("editor move = %q", msg)
	}
	mustCall(t, b, "tag", TagIn{ID: p.ID, Tags: []string{"ok"}}, nil)
	_ = owner
}
