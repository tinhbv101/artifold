package mcpserver

import (
	"context"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestMCP_LockAndUnlock(t *testing.T) {
	e := newEnv(t)
	owner, key := e.user(t, "a@example.com")
	b, keyB := e.user(t, "b@example.com")
	a, editor := e.session(t, key), e.session(t, keyB)
	var p, other PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Chốt", Files: site("x")}, &p)
	mustCall(t, a, "publish", PublishIn{Title: "Khác", Files: site("y")}, &other)
	if err := e.pages.SetShare(context.Background(), owner, p.ID, b.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	yes, no := true, false
	if msg := call(t, editor, "lock", LockIn{ID: p.ID, Locked: &yes}, nil); !strings.Contains(msg, "owner") {
		t.Errorf("an editor locks: %s", msg)
	}
	var out LockOut
	mustCall(t, a, "lock", LockIn{ID: p.ID, EditorsToo: &yes}, &out)
	if out.Locked || !out.EditorsToo {
		t.Errorf("only the setting = %+v", out)
	}
	mustCall(t, a, "lock", LockIn{ID: p.ID, Locked: &yes}, &out)
	if !out.Locked || out.LockedBy == "" || out.LockedAt == "" {
		t.Errorf("locked = %+v", out)
	}
	if msg := call(t, a, "rename", RenameIn{ID: p.ID, Title: "Mới"}, nil); !strings.Contains(msg, "refused: ") {
		t.Errorf("rename: %s", msg)
	}
	if msg := call(t, editor, "lock", LockIn{ID: p.ID, Locked: &no}, nil); !strings.Contains(msg, "their own lock") {
		t.Errorf("an editor undoes the owner's lock: %s", msg)
	}
	var list ListOut
	mustCall(t, a, "list", ListIn{Locked: true}, &list)
	if len(list.Pages) != 1 || list.Pages[0].ID != p.ID || !list.Pages[0].Locked {
		t.Errorf("filtered = %+v", list.Pages)
	}
	mustCall(t, a, "lock", LockIn{ID: p.ID, Locked: &no}, &out)
	if out.Locked {
		t.Errorf("unlocked = %+v", out)
	}
	msg := ""
	for n := 0; n < 40 && msg == ""; n++ {
		msg = call(t, a, "lock", LockIn{ID: p.ID, Locked: []*bool{&yes, &no}[n%2]}, nil)
	}
	if !strings.Contains(msg, "quá nhanh") {
		t.Errorf("many turns: %q", msg)
	}
}
