package auth

import (
	"context"
	"testing"
)

func TestUserLanguageDefaultsToVietnameseAndPersists(t *testing.T) {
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
	got, err := s.SessionUser(ctx, tok)
	if err != nil || got.Lang != "vi" {
		t.Fatalf("default lang = %q, %v", got.Lang, err)
	}
	if err := s.SetLang(ctx, u.ID, "en"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.SessionUser(ctx, tok); got.Lang != "en" {
		t.Fatalf("session lang = %q", got.Lang)
	}
	if got, _ := s.UserByID(ctx, u.ID); got.Lang != "en" {
		t.Fatalf("by id lang = %q", got.Lang)
	}
	if got, _ := s.UserByEmail(ctx, testAdmin); got.Lang != "en" {
		t.Fatalf("by email lang = %q", got.Lang)
	}
	if err := s.SetLang(ctx, u.ID, "fr"); err == nil {
		t.Fatal("unsupported language accepted")
	}
}
