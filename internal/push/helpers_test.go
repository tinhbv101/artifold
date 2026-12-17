package push

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/pages"
)

type fixture struct {
	d          *sql.DB
	store      *auth.Store
	ps         *pages.Service
	devices    *Store
	alice, bob auth.User
	page       pages.Page
}

// newFixture opens a fresh DB with alice's page "Kế hoạch" shared with bob.
func newFixture(t *testing.T) fixture {
	t.Helper()
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, store, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 2 << 20, MaxFiles: 20}, nil, time.Now)
	user := func(email, name string) auth.User {
		if err := store.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := store.UpsertUser(ctx, email, name, "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	f := fixture{d: d, store: store, ps: ps, devices: NewStore(d, time.Now), alice: user("alice@example.com", "Alice"), bob: user("bob@example.com", "")}
	if f.page, err = ps.Create(ctx, f.alice, "Kế hoạch", []pages.File{{Path: "index.html", Data: []byte("<p>x</p>")}}); err != nil {
		t.Fatal(err)
	}
	if err := ps.SetShare(ctx, f.alice, f.page.ID, f.bob.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	return f
}
