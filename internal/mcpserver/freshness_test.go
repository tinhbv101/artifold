package mcpserver

import (
	"context"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestMCP_ListOutdatedPages(t *testing.T) {
	e := newEnv(t)
	u, key := e.user(t, "a@example.com")
	a := e.session(t, key)
	var old, fresh PublishOut
	mustCall(t, a, "publish", PublishIn{Title: "Old", Files: site("x")}, &old)
	mustCall(t, a, "publish", PublishIn{Title: "New", Files: site("y")}, &fresh)
	if err := e.pages.SetFreshness(context.Background(), u, old.ID, pages.FreshnessPlan{Person: u.Email, Day: time.Now().Format(time.DateOnly)}); err != nil {
		t.Fatal(err)
	}
	var list ListOut
	mustCall(t, a, "list", ListIn{}, &list)
	if len(list.Pages) != 2 {
		t.Fatalf("list = %+v", list.Pages)
	}
	for _, p := range list.Pages {
		if p.Outdated != (p.ID == old.ID) {
			t.Errorf("%s outdated = %v", p.Title, p.Outdated)
		}
	}
	mustCall(t, a, "list", ListIn{Outdated: true}, &list)
	if len(list.Pages) != 1 || list.Pages[0].ID != old.ID {
		t.Errorf("filtered = %+v", list.Pages)
	}
}
