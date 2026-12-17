package auth

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/db"
)

const testAdmin = "admin@example.com"

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newTestStore(t *testing.T) (*Store, *sql.DB, *clock) {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	return NewStore(d, " Admin@Example.com ", time.Hour, c.now), d, c
}

func TestNormalizeEmail(t *testing.T) {
	tests := []struct{ in, want string }{
		{" Tinh@Example.COM ", "tinh@example.com"},
		{"a@x.com", "a@x.com"},
		{"\tB@X.COM\n", "b@x.com"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := NormalizeEmail(tt.in); got != tt.want {
			t.Errorf("NormalizeEmail(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestIsAllowed(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	if err := s.AddAllowed(ctx, "A@x.com"); err != nil {
		t.Fatalf("AddAllowed: %v", err)
	}
	tests := []struct {
		email string
		want  bool
	}{
		{"a@x.com ", true},
		{"unknown@x.com", false},
		{testAdmin, true},
		{" ADMIN@example.com", true},
	}
	for _, tt := range tests {
		got, err := s.IsAllowed(ctx, tt.email)
		if err != nil || got != tt.want {
			t.Errorf("IsAllowed(%q) = %v, %v; want %v", tt.email, got, err, tt.want)
		}
	}

	list, err := s.ListAllowed(ctx)
	if err != nil || len(list) != 1 || list[0].Email != "a@x.com" || !list[0].AddedAt.Equal(time.Unix(1_700_000_000, 0)) {
		t.Errorf("ListAllowed = %+v, %v", list, err)
	}
	if err := s.AddAllowed(ctx, " a@X.com"); err != nil {
		t.Errorf("AddAllowed duplicate: %v", err)
	}
	if err := s.AddAllowed(ctx, "  "); err == nil {
		t.Error("AddAllowed blank: want error")
	}
}

func TestRemoveAllowed_RevokesEverything(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	if err := s.AddAllowed(ctx, "u@x.com"); err != nil {
		t.Fatal(err)
	}
	u, err := s.UpsertUser(ctx, "U@x.com", "U", "")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO api_keys(user_id, name, prefix, key_hash, created_at) VALUES (?, 'k', 'p1', 'h', 1)`, u.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('pg', ?, 't', 1, 1, 1);
		INSERT INTO page_links(page_id, token, created_at) VALUES ('pg', 'tok', 1)`, u.ID); err != nil {
		t.Fatal(err)
	}

	if err := s.RemoveAllowed(ctx, " U@X.com"); err != nil {
		t.Fatalf("RemoveAllowed: %v", err)
	}
	if _, err := s.SessionUser(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("SessionUser after remove: err = %v, want ErrNoSession", err)
	}
	revoked := func() sql.NullInt64 {
		var r sql.NullInt64
		if err := d.QueryRow(`SELECT revoked_at FROM api_keys WHERE prefix = 'p1'`).Scan(&r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	if !revoked().Valid {
		t.Error("api key not revoked")
	}
	var links int
	if err := d.QueryRow(`SELECT count(*) FROM page_links`).Scan(&links); err != nil || links != 0 {
		t.Errorf("public links left after remove: %d %v", links, err)
	}
	if err := s.AddAllowed(ctx, "u@x.com"); err != nil {
		t.Fatal(err)
	}
	if !revoked().Valid {
		t.Error("api key un-revoked after AddAllowed")
	}
}

func TestRemoveAllowed_AdminRefused(t *testing.T) {
	s, _, _ := newTestStore(t)
	if err := s.RemoveAllowed(context.Background(), " ADMIN@example.com"); err == nil {
		t.Error("RemoveAllowed(admin): want error")
	}
}

func TestSessionUser(t *testing.T) {
	s, d, c := newTestStore(t)
	ctx := context.Background()
	if err := s.AddAllowed(ctx, "u@x.com"); err != nil {
		t.Fatal(err)
	}
	user, err := s.UpsertUser(ctx, "u@x.com", "User", "https://a/u.png")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := s.UpsertUser(ctx, testAdmin, "Admin", "")
	if err != nil {
		t.Fatal(err)
	}
	userTok, err := s.CreateSession(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	adminTok, err := s.CreateSession(ctx, admin.ID)
	if err != nil {
		t.Fatal(err)
	}

	var stored string
	if err := d.QueryRow(`SELECT token_hash FROM sessions WHERE user_id = ?`, user.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == userTok {
		t.Error("DB stores the raw token")
	}

	got, err := s.SessionUser(ctx, userTok)
	if err != nil || got.ID != user.ID || got.Email != "u@x.com" || got.Name != "User" || got.AvatarURL != "https://a/u.png" || got.IsAdmin {
		t.Errorf("SessionUser(user) = %+v, %v", got, err)
	}
	got, err = s.SessionUser(ctx, adminTok)
	if err != nil || got.ID != admin.ID || !got.IsAdmin {
		t.Errorf("SessionUser(admin) = %+v, %v", got, err)
	}
	if _, err := s.SessionUser(ctx, "unknown"); !errors.Is(err, ErrNoSession) {
		t.Errorf("unknown token: err = %v", err)
	}

	if err := s.DeleteSession(ctx, adminTok); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, adminTok); !errors.Is(err, ErrNoSession) {
		t.Errorf("deleted session: err = %v", err)
	}

	c.t = c.t.Add(time.Hour + time.Second)
	if _, err := s.SessionUser(ctx, userTok); !errors.Is(err, ErrNoSession) {
		t.Errorf("expired session: err = %v", err)
	}
}

func TestUpsertUser_UpdatesExisting(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	a, err := s.UpsertUser(ctx, "U@x.com ", "Old", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.UpsertUser(ctx, "u@x.com", "New", "pic")
	if err != nil {
		t.Fatal(err)
	}
	if a.ID != b.ID || b.Email != "u@x.com" || b.Name != "New" || b.AvatarURL != "pic" {
		t.Errorf("upsert: a=%+v b=%+v", a, b)
	}
}

func TestUserByID(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	admin, err := s.UpsertUser(ctx, testAdmin, "Admin", "")
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.UserByID(ctx, admin.ID)
	if err != nil || got.Email != testAdmin || !got.IsAdmin || !admin.IsAdmin {
		t.Errorf("UserByID = %+v, %v (upsert %+v)", got, err, admin)
	}
	if _, err := s.UserByID(ctx, 9999); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("unknown id: err = %v, want sql.ErrNoRows", err)
	}
}

func TestSessionUser_RechecksWhitelist(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	if err := s.AddAllowed(ctx, "u@x.com"); err != nil {
		t.Fatal(err)
	}
	u, err := s.UpsertUser(ctx, "u@x.com", "U", "")
	if err != nil {
		t.Fatal(err)
	}
	tok, err := s.CreateSession(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Session row survives; only the whitelist row goes.
	if _, err := d.Exec(`DELETE FROM allowed_emails WHERE email = 'u@x.com'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SessionUser(ctx, tok); !errors.Is(err, ErrNoSession) {
		t.Errorf("err = %v, want ErrNoSession", err)
	}
}

func TestPurgeExpiredSessions(t *testing.T) {
	s, d, c := newTestStore(t)
	ctx := context.Background()
	u, err := s.UpsertUser(ctx, "a@x.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSession(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(30 * time.Minute)
	if _, err := s.CreateSession(ctx, u.ID); err != nil {
		t.Fatal(err)
	}
	c.t = c.t.Add(31 * time.Minute) // first session expired, second still valid
	n, err := s.PurgeExpiredSessions(ctx)
	if err != nil || n != 1 {
		t.Fatalf("purged %d, err %v; want 1", n, err)
	}
	var left int
	if err := d.QueryRow(`SELECT count(*) FROM sessions`).Scan(&left); err != nil || left != 1 {
		t.Fatalf("left %d, err %v; want 1", left, err)
	}
}

func TestRemoveAllowedDeletesNotionConnection(t *testing.T) {
	s, d, _ := newTestStore(t)
	ctx := context.Background()
	if err := s.AddAllowed(ctx, "u@example.com"); err != nil {
		t.Fatal(err)
	}
	u, err := s.UpsertUser(ctx, "u@example.com", "U", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.Exec(`INSERT INTO notion_connections(user_id, token_enc, workspace_name, created_at) VALUES (?, x'00', 'ws', 1)`, u.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveAllowed(ctx, "u@example.com"); err != nil {
		t.Fatalf("RemoveAllowed: %v", err)
	}
	var n int
	if err := d.QueryRow(`SELECT count(*) FROM notion_connections`).Scan(&n); err != nil || n != 0 {
		t.Errorf("notion connections left: %d %v", n, err)
	}
}

func TestUserByEmail(t *testing.T) {
	s, _, _ := newTestStore(t)
	ctx := context.Background()
	u, err := s.UpsertUser(ctx, "u@example.com", "U", "")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.UserByEmail(ctx, " U@Example.com"); err != nil || got.ID != u.ID || got.Name != "U" {
		t.Errorf("UserByEmail = %+v, %v", got, err)
	}
	if _, err := s.UserByEmail(ctx, "nobody@example.com"); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("unknown email: err = %v, want sql.ErrNoRows", err)
	}
}
