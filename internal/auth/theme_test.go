package auth

import (
	"context"
	"errors"
	"testing"
)

func TestUserThemeDefaultsToSystemAndPersists(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	u, err := s.UpsertUser(ctx, testAdmin, "A", "")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.SessionUser(ctx, tok); err != nil || got.Theme != "system" {
		t.Fatalf("default theme = %q, %v", got.Theme, err)
	}
	if err := s.SetTheme(ctx, u.ID, "dark"); err != nil {
		t.Fatal(err)
	}
	bySession, _ := s.SessionUser(ctx, tok)
	byID, _ := s.UserByID(ctx, u.ID)
	byEmail, _ := s.UserByEmail(ctx, testAdmin)
	for name, got := range map[string]User{"session": bySession, "id": byID, "email": byEmail} {
		if got.Theme != "dark" {
			t.Errorf("theme by %s = %q", name, got.Theme)
		}
	}
	if err := s.SetTheme(ctx, u.ID, "sepia"); !errors.Is(err, ErrBadTheme) {
		t.Fatalf("unknown theme: %v", err)
	}
}
