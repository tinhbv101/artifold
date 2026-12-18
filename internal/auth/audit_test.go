package auth

import (
	"context"
	"testing"
)

func TestWhitelistAudit(t *testing.T) {
	s, _, _ := newTestStore(t)
	type call struct {
		actor  int64
		action string
		email  any
	}
	var calls []call
	s.OnAudit(func(_ context.Context, actor int64, action, pageID string, d map[string]any) {
		calls = append(calls, call{actor, action, d["email"]})
	})
	bg := context.Background()
	if err := s.AddAllowed(bg, "setup@x.com"); err != nil {
		t.Fatal(err)
	}
	ctx := WithUser(bg, User{ID: 7}, "")
	if err := s.AddAllowed(ctx, " New@X.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveAllowed(ctx, "new@x.com"); err != nil {
		t.Fatal(err)
	}
	want := []call{{7, "whitelist_add", "new@x.com"}, {7, "whitelist_remove", "new@x.com"}}
	if len(calls) != 2 || calls[0] != want[0] || calls[1] != want[1] {
		t.Fatalf("calls = %v", calls)
	}
}
