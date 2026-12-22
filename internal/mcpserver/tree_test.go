package mcpserver

import (
	"strings"
	"testing"
)

func confirmCode(t *testing.T, msg string) string {
	t.Helper()
	_, code, ok := strings.Cut(msg, `confirm: "`)
	if !ok {
		t.Fatalf("no confirm code in %q", msg)
	}
	return strings.TrimSuffix(code, `"`)
}

func TestMCP_PageTreeAndMoveParent(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	a, b := e.session(t, keyA), e.session(t, keyB)
	var root, child PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Gốc", Files: site("x")}, &root)
	mustCall(t, a, "publish", PublishIn{Title: "Con", Files: site("y")}, &child)
	var made FoldersOut
	mustCall(t, a, "folders", FoldersIn{Action: "create", Name: "Wiki"}, &made)
	mustCall(t, a, "move", MoveIn{ID: child.ID, FolderID: made.Folder.ID}, nil)

	parent := root.ID
	mustCall(t, a, "move", MoveIn{ID: child.ID, ParentID: &parent}, nil)
	var tree PageTreeOut
	mustCall(t, a, "page_tree", PageTreeIn{}, &tree)
	if len(tree.Nodes) != 2 || tree.Nodes[0].ID != root.ID || tree.Nodes[1].ParentID != root.ID || tree.Nodes[1].Depth != 1 {
		t.Fatalf("tree = %+v", tree.Nodes)
	}
	var list ListOut
	mustCall(t, a, "list", ListIn{Parent: root.ID}, &list)
	if len(list.Pages) != 1 || list.Pages[0].ID != child.ID || list.Pages[0].FolderID != made.Folder.ID {
		t.Fatalf("children = %+v (the tree move must keep the folder)", list.Pages)
	}

	mustCall(t, a, "share", ShareIn{ID: root.ID, Email: "b@example.com", Role: "edit"}, nil)
	on := true
	msg := call(t, a, "move", MoveIn{ID: child.ID, InheritAccess: &on}, nil)
	if !strings.Contains(msg, "confirm") || !strings.Contains(msg, "1 người") {
		t.Fatalf("unconfirmed inherit = %q", msg)
	}
	if msg := call(t, b, "read", ReadIn{ID: child.ID}, nil); msg != "not found" {
		t.Fatalf("b reads before confirm: %q", msg)
	}
	if msg := call(t, a, "move", MoveIn{ID: child.ID, InheritAccess: &on, Confirm: "true"}, nil); !strings.Contains(msg, "needs confirm") {
		t.Fatalf("a guessed confirm = %q", msg)
	}
	mustCall(t, a, "move", MoveIn{ID: child.ID, InheritAccess: &on, Confirm: confirmCode(t, msg)}, nil)
	mustCall(t, b, "page_tree", PageTreeIn{Root: root.ID}, &tree)
	if len(tree.Nodes) != 1 || tree.Nodes[0].ID != child.ID || !tree.Nodes[0].InheritAccess {
		t.Fatalf("b subtree = %+v", tree.Nodes)
	}
	mustCall(t, a, "delete", IDIn{ID: root.ID}, nil)
	msg = call(t, a, "restore", RestoreIn{ID: root.ID}, nil)
	if !strings.Contains(msg, "needs confirm") {
		t.Fatalf("restoring the parent = %q", msg)
	}
	mustCall(t, a, "restore", RestoreIn{ID: root.ID, Confirm: confirmCode(t, msg)}, nil)
	if msg := call(t, a, "move", MoveIn{ID: root.ID, ParentID: &child.ID}, nil); !strings.Contains(msg, "trang con") {
		t.Errorf("cycle = %q", msg)
	}
}
