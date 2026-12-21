package auth

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"teampages/internal/config"
)

func invitePage(t *testing.T, s *Store, d *sql.DB, pageID, email string, expires time.Time, trashed bool) {
	t.Helper()
	ctx := context.Background()
	if err := s.AddAllowed(ctx, "owner@example.com"); err != nil {
		t.Fatal(err)
	}
	owner, err := s.UpsertUser(ctx, "owner@example.com", "Owner", "")
	if err != nil {
		t.Fatal(err)
	}
	var deleted any
	if trashed {
		deleted = 1
	}
	if _, err := d.Exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, deleted_at) VALUES (?, ?, 't', 1, 1, 1, ?)`,
		pageID, owner.ID, deleted); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO page_guests(page_id, email, role, invited_by, created_at, expires_at) VALUES (?, ?, 'view', ?, 1, ?)`,
		pageID, email, owner.ID, expires.Unix()); err != nil {
		t.Fatal(err)
	}
}

func TestGuestSignInNeedsLiveInvite(t *testing.T) {
	future, past := time.Now().Add(time.Hour), time.Now().Add(-time.Hour)
	tests := []struct {
		name    string
		expires time.Time
		trashed bool
		invite  bool
		want    bool
	}{
		{"live invite", future, false, true, true},
		{"expired invite", past, false, true, false},
		{"invite on trashed page", future, true, true, false},
		{"no invite", future, false, false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, d, _ := newTestStore(t)
			ctx := context.Background()
			if tt.invite {
				invitePage(t, s, d, "p1", "guest@out.test", tt.expires, tt.trashed)
			}
			g, err := NewGoogle(config.Config{AppOrigin: "https://app.test", GoogleClientID: "id", GoogleClientSecret: "secret"}, s)
			if err != nil {
				t.Fatal(err)
			}
			u, err := g.handleClaims(ctx, " Guest@Out.test ", true, "Khách", "")
			if !tt.want {
				if !errors.Is(err, ErrNotAllowed) {
					t.Fatalf("handleClaims err = %v, want ErrNotAllowed", err)
				}
				return
			}
			if err != nil || !u.External || u.IsAdmin {
				t.Fatalf("handleClaims = %+v, %v; want an external user", u, err)
			}
			tok, err := s.CreateSession(ctx, u.ID)
			if err != nil {
				t.Fatal(err)
			}
			su, err := s.SessionUser(ctx, tok)
			if err != nil || !su.External {
				t.Fatalf("SessionUser = %+v, %v; want external", su, err)
			}
			byID, err := s.UserByID(ctx, u.ID)
			if err != nil || !byID.External {
				t.Fatalf("UserByID = %+v, %v; want external", byID, err)
			}
			if _, err := d.Exec(`UPDATE page_guests SET expires_at = ?`, past.Unix()); err != nil {
				t.Fatal(err)
			}
			if _, err := s.SessionUser(ctx, tok); !errors.Is(err, ErrNoSession) {
				t.Fatalf("SessionUser after expiry = %v, want ErrNoSession", err)
			}
		})
	}
}

func TestMemberIsNotExternal(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	invitePage(t, s, d, "p1", "member@example.com", time.Now().Add(time.Hour), false)
	if err := s.AddAllowed(ctx, "member@example.com"); err != nil {
		t.Fatal(err)
	}
	u, err := s.UpsertUser(ctx, "member@example.com", "M", "")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	su, err := s.SessionUser(ctx, tok)
	if err != nil || su.External {
		t.Fatalf("SessionUser = %+v, %v; want a member", su, err)
	}
	byID, err := s.UserByID(ctx, u.ID)
	if err != nil || byID.External {
		t.Fatalf("UserByID = %+v, %v; want a member", byID, err)
	}
}

func TestGuestGetsNoMobileCode(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	invitePage(t, s, d, "p1", "guest@out.test", time.Now().Add(time.Hour), false)
	u, err := s.UpsertUser(ctx, "guest@out.test", "G", "")
	if err != nil {
		t.Fatal(err)
	}
	verifier := "0123456789012345678901234567890123456789abc"
	code, err := s.CreateMobileCode(ctx, u.ID, challengeOf(verifier))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ExchangeMobileCode(ctx, code, verifier); !errors.Is(err, ErrInvalidCode) {
		t.Fatalf("ExchangeMobileCode = %v, want ErrInvalidCode", err)
	}
}
