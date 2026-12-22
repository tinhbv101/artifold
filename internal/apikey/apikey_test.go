package apikey

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

type fixture struct {
	svc   *Service
	store *auth.Store
	db    *sql.DB
	clock *clock
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	st := auth.NewStore(d, "admin@example.com", time.Hour, c.now)
	return fixture{svc: NewService(d, st, c.now), store: st, db: d, clock: c}
}

func (f fixture) user(t *testing.T, email string) auth.User {
	t.Helper()
	ctx := context.Background()
	if err := f.store.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := f.store.UpsertUser(ctx, email, "", "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (f fixture) lastUsed(t *testing.T, id int64) sql.NullInt64 {
	t.Helper()
	var v sql.NullInt64
	if err := f.db.QueryRow(`SELECT last_used_at FROM api_keys WHERE id = ?`, id).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

var keyFormat = regexp.MustCompile(`^tp_[0-9a-f]{8}_[A-Za-z0-9_-]{43}$`)

func TestCreateVerify(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u@x.com")

	plain, k, err := f.svc.Create(ctx, u.ID, "  laptop ")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !keyFormat.MatchString(plain) {
		t.Errorf("plaintext %q does not match format", plain)
	}
	if k.ID == 0 || k.Name != "laptop" || k.Prefix != plain[3:11] || !k.CreatedAt.Equal(f.clock.t) || k.LastUsedAt != nil || k.RevokedAt != nil {
		t.Errorf("key = %+v", k)
	}
	var stored string
	if err := f.db.QueryRow(`SELECT key_hash FROM api_keys WHERE id = ?`, k.ID).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, plain[12:]) {
		t.Error("DB stores the raw secret")
	}

	got, err := f.svc.Verify(ctx, plain)
	if err != nil || got.ID != u.ID || got.Email != "u@x.com" {
		t.Errorf("Verify = %+v, %v", got, err)
	}

	last := plain[len(plain)-1]
	swap := byte('A')
	if last == 'A' {
		swap = 'B'
	}
	bad := []string{"", "tp_", "Bearer x", plain[:len(plain)-1] + string(swap), "tp_00000000_" + plain[12:], plain + "x"}
	for _, s := range bad {
		if _, err := f.svc.Verify(ctx, s); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("Verify(%q) err = %v, want ErrInvalidKey", s, err)
		}
	}
}

func TestVerify_LastUsedThrottled(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u@x.com")
	plain, k, err := f.svc.Create(ctx, u.ID, "k")
	if err != nil {
		t.Fatal(err)
	}
	start := f.clock.t.Unix()
	steps := []struct {
		advance time.Duration
		want    int64
	}{
		{0, start},
		{30 * time.Second, start},
		{31 * time.Second, start + 61},
	}
	for i, s := range steps {
		f.clock.t = f.clock.t.Add(s.advance)
		if _, err := f.svc.Verify(ctx, plain); err != nil {
			t.Fatalf("step %d: Verify: %v", i, err)
		}
		if got := f.lastUsed(t, k.ID); got.Int64 != s.want {
			t.Errorf("step %d: last_used_at = %v, want %d", i, got, s.want)
		}
	}
}

func TestVerify_RevokedAndRemoved(t *testing.T) {
	tests := []struct {
		name     string
		breakKey func(f fixture, u auth.User, k Key) error
	}{
		{"revoked", func(f fixture, u auth.User, k Key) error {
			return f.svc.Revoke(context.Background(), u.ID, k.ID)
		}},
		// Bypass RemoveAllowed (which also revokes) so the whitelist check itself is tested.
		{"removed from whitelist", func(f fixture, u auth.User, k Key) error {
			_, err := f.db.Exec(`DELETE FROM allowed_emails WHERE email = ?`, u.Email)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			ctx := context.Background()
			u := f.user(t, "u@x.com")
			plain, k, err := f.svc.Create(ctx, u.ID, "k")
			if err != nil {
				t.Fatal(err)
			}
			if err := tt.breakKey(f, u, k); err != nil {
				t.Fatal(err)
			}
			if _, err := f.svc.Verify(ctx, plain); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("Verify err = %v, want ErrInvalidKey", err)
			}
		})
	}
}

func TestRevoke_OtherUser(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	owner := f.user(t, "owner@x.com")
	other := f.user(t, "other@x.com")
	plain, k, err := f.svc.Create(ctx, owner.ID, "k")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Revoke(ctx, other.ID, k.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Revoke(other) err = %v, want ErrNotFound", err)
	}
	if err := f.svc.Revoke(ctx, owner.ID, 9999); !errors.Is(err, ErrNotFound) {
		t.Errorf("Revoke(missing) err = %v, want ErrNotFound", err)
	}
	if got, err := f.svc.Verify(ctx, plain); err != nil || got.ID != owner.ID {
		t.Errorf("Verify after foreign revoke = %+v, %v", got, err)
	}
}

func TestList(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u@x.com")
	other := f.user(t, "o@x.com")
	_, a, err := f.svc.Create(ctx, u.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Create(ctx, u.ID, "b"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.svc.Create(ctx, other.ID, "c"); err != nil {
		t.Fatal(err)
	}
	f.clock.t = f.clock.t.Add(time.Minute)
	if err := f.svc.Revoke(ctx, u.ID, a.ID); err != nil {
		t.Fatal(err)
	}

	keys, err := f.svc.List(ctx, u.ID)
	if err != nil || len(keys) != 2 {
		t.Fatalf("List = %+v, %v", keys, err)
	}
	var revoked *Key
	for i := range keys {
		if keys[i].ID == a.ID {
			revoked = &keys[i]
		}
	}
	if revoked == nil || revoked.RevokedAt == nil || !revoked.RevokedAt.Equal(f.clock.t) {
		t.Errorf("revoked key in list = %+v", revoked)
	}
}

func TestCreate_NameValidation(t *testing.T) {
	f := newFixture(t)
	u := f.user(t, "u@x.com")
	tests := []struct {
		name    string
		wantErr bool
	}{
		{"", true},
		{"   ", true},
		{strings.Repeat("a", 101), true},
		{strings.Repeat("a", 100), false},
		{strings.Repeat("ả", 100), false},
	}
	for _, tt := range tests {
		_, _, err := f.svc.Create(context.Background(), u.ID, tt.name)
		if (err != nil) != tt.wantErr {
			t.Errorf("Create(name len %d) err = %v, wantErr %v", len(tt.name), err, tt.wantErr)
		}
	}
}

func TestScopedKeys(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	u := f.user(t, "u@x.com")
	full, k, err := f.svc.Create(ctx, u.ID, "laptop")
	if err != nil || k.Scope != ScopeFull {
		t.Fatalf("Create = %+v %v", k, err)
	}
	for _, scope := range []string{ScopeRead, ScopeClips} {
		plain, k, err := f.svc.CreateScoped(ctx, u.ID, scope, scope)
		if err != nil || k.Scope != scope {
			t.Fatalf("CreateScoped(%s) = %+v %v", scope, k, err)
		}
		if _, err := f.svc.Verify(ctx, plain); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("%s key passed the full-access check: %v", scope, err)
		}
		got, gotScope, err := f.svc.Lookup(ctx, plain)
		if err != nil || got.ID != u.ID || gotScope != scope {
			t.Fatalf("Lookup(%s) = %+v %q %v", scope, got, gotScope, err)
		}
	}
	if _, scope, err := f.svc.Lookup(ctx, full); err != nil || scope != ScopeFull {
		t.Fatalf("Lookup(full) = %q %v", scope, err)
	}
	if _, _, err := f.svc.Lookup(ctx, "tp_nope"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("Lookup(bad) = %v", err)
	}
	for _, bad := range []string{"", "admin"} {
		if _, _, err := f.svc.CreateScoped(ctx, u.ID, "x", bad); err == nil {
			t.Fatalf("scope %q accepted", bad)
		}
	}
	list, _ := f.svc.List(ctx, u.ID)
	if len(list) != 3 || list[0].Scope != ScopeClips || list[1].Scope != ScopeRead || list[2].Scope != ScopeFull {
		t.Fatalf("list = %+v", list)
	}
}
