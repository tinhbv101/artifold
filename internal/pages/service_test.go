package pages

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
)

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time      { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) { c.mu.Lock(); c.t = c.t.Add(d); c.mu.Unlock() }

type env struct {
	svc     *Service
	users   *auth.Store
	dataDir string
	clock   *clock
}

func newEnv(t testing.TB) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { d.Close() })
	c := &clock{t: time.Unix(1_700_000_000, 0)}
	users := auth.NewStore(d, "admin@example.com", time.Hour, c.now)
	dataDir := t.TempDir()
	return &env{svc: NewService(d, users, dataDir, testLimits, testMarkers, c.now), users: users, dataDir: dataDir, clock: c}
}

// user whitelists and creates a user.
func (e *env) user(t testing.TB, email string) auth.User {
	t.Helper()
	ctx := context.Background()
	if err := e.users.AddAllowed(ctx, email); err != nil {
		t.Fatal(err)
	}
	u, err := e.users.UpsertUser(ctx, email, email, "")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func site(body string) []File {
	return []File{{Path: "index.html", Data: []byte(body)}, {Path: "css/main style.css", Data: []byte("body{}")}}
}

func (e *env) create(t testing.TB, u auth.User, title string) Page {
	t.Helper()
	p, err := e.svc.Create(context.Background(), u, title, site("v1"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return p
}

func TestCreateAndGet(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, other := e.user(t, "owner@x.com"), e.user(t, "other@x.com")
	p, err := e.svc.Create(ctx, owner, "  My page  ", site("hello"))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.ID) != 36 || p.Title != "My page" || p.OwnerEmail != "owner@x.com" || p.OwnerID != owner.ID {
		t.Errorf("page = %+v", p)
	}
	if p.MyRole != RoleOwner || p.CurrentVersion != 1 || p.TeamAccess != RoleNone || p.DeletedAt != nil {
		t.Errorf("page = %+v", p)
	}
	got, err := e.svc.Get(ctx, owner, p.ID)
	if err != nil || got.MyRole != RoleOwner || got.CurrentVersion != 1 || !got.CreatedAt.Equal(e.clock.now()) {
		t.Errorf("Get = %+v, %v", got, err)
	}
	b, err := os.ReadFile(e.svc.FileOnDisk(p.ID, 1, "index.html"))
	if err != nil || string(b) != "hello" {
		t.Errorf("index.html on disk = %q, %v", b, err)
	}
	if _, err := os.Stat(e.svc.FileOnDisk(p.ID, 1, "css/main style.css")); err != nil {
		t.Errorf("css on disk: %v", err)
	}
	if _, err := e.svc.Get(ctx, other, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger Get err = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.Get(ctx, owner, "no-such-id"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing Get err = %v", err)
	}
}

func TestCreate_Invalid(t *testing.T) {
	e := newEnv(t)
	owner := e.user(t, "owner@x.com")
	long := make([]rune, 201)
	for i := range long {
		long[i] = 'é'
	}
	tests := []struct {
		name, title string
		files       []File
	}{
		{"blank title", "   ", site("x")},
		{"title too long", string(long), site("x")},
		{"no index", "t", []File{{Path: "a.html", Data: []byte("x")}}},
	}
	for _, tt := range tests {
		if _, err := e.svc.Create(context.Background(), owner, tt.title, tt.files); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", tt.name, err)
		}
	}
	if _, err := e.svc.Create(context.Background(), owner, string(long[:200]), site("x")); err != nil {
		t.Errorf("200-char title: %v", err)
	}
}

func TestNewVersion_Conflict(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p := e.create(t, owner, "t")
	title := "renamed"
	e.clock.add(time.Minute)
	got, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("v2"), &title)
	if err != nil || got.CurrentVersion != 2 || got.Title != "renamed" || !got.UpdatedAt.Equal(e.clock.now()) {
		t.Fatalf("NewVersion = %+v, %v", got, err)
	}
	_, err = e.svc.NewVersion(ctx, owner, p.ID, 1, site("v2b"), nil)
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.Current != 2 {
		t.Fatalf("err = %v, want ConflictError{2}", err)
	}
	v1, err := e.svc.ReadFiles(ctx, owner, p.ID, 1)
	if err != nil || string(v1[findFile(v1, "index.html")].Data) != "v1" {
		t.Errorf("ReadFiles v1 = %v, %v", v1, err)
	}
	cur, err := e.svc.ReadFiles(ctx, owner, p.ID, 0)
	if err != nil || len(cur) != 2 || string(cur[findFile(cur, "index.html")].Data) != "v2" {
		t.Errorf("ReadFiles current = %v, %v", cur, err)
	}
	if _, err := e.svc.ReadFiles(ctx, owner, p.ID, 3); !errors.Is(err, ErrNotFound) {
		t.Errorf("ReadFiles v3 err = %v", err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 2, []File{{Path: "x.css"}}, nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("no index err = %v", err)
	}
}

func findFile(fs []File, p string) int {
	for i, f := range fs {
		if f.Path == p {
			return i
		}
	}
	return -1
}

func TestNewVersion_Concurrent(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p := e.create(t, owner, "t")
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = e.svc.NewVersion(ctx, owner, p.ID, 1, site("race"), nil)
		}()
	}
	wg.Wait()
	ok, conflicts := 0, 0
	for _, err := range errs {
		var ce *ConflictError
		switch {
		case err == nil:
			ok++
		case errors.As(err, &ce) && ce.Current == 2:
			conflicts++
		default:
			t.Errorf("unexpected err %v", err)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatalf("ok=%d conflicts=%d", ok, conflicts)
	}
	entries, err := os.ReadDir(filepath.Join(e.dataDir, "tmp"))
	if err != nil || len(entries) != 0 {
		t.Errorf("tmp entries = %v, %v", entries, err)
	}
	versions, _ := os.ReadDir(filepath.Join(e.dataDir, "pages", p.ID))
	if len(versions) != 2 {
		t.Errorf("version folders = %d, want 2", len(versions))
	}
}

func TestPermissions(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		role                                 Role
		newVersion, rename, del, share, team error
	}{
		{RoleView, ErrForbidden, ErrForbidden, ErrForbidden, ErrForbidden, ErrForbidden},
		{RoleEdit, nil, nil, ErrForbidden, ErrForbidden, ErrForbidden},
		{RoleOwner, nil, nil, nil, nil, nil},
		{RoleNone, ErrNotFound, ErrNotFound, ErrNotFound, ErrNotFound, ErrNotFound},
	}
	for _, tt := range tests {
		e := newEnv(t)
		owner := e.user(t, "owner@x.com")
		e.user(t, "c@x.com")
		p := e.create(t, owner, "t")
		u := owner
		if tt.role != RoleOwner {
			u = e.user(t, "u@x.com")
		}
		if tt.role == RoleView || tt.role == RoleEdit {
			if err := e.svc.SetShare(ctx, owner, p.ID, u.Email, tt.role); err != nil {
				t.Fatal(err)
			}
		}
		_, readErr := e.svc.Get(ctx, u, p.ID)
		_, filesErr := e.svc.ReadFiles(ctx, u, p.ID, 0)
		_, sharesErr := e.svc.ListShares(ctx, u, p.ID)
		_, nvErr := e.svc.NewVersion(ctx, u, p.ID, 1, site("v2"), nil)
		checks := []struct {
			op        string
			got, want error
		}{
			{"Get", readErr, notFoundIfNone(tt.role)},
			{"ReadFiles", filesErr, notFoundIfNone(tt.role)},
			{"ListShares", sharesErr, tt.share},
			{"NewVersion", nvErr, tt.newVersion},
			{"Rename", e.svc.Rename(ctx, u, p.ID, "new"), tt.rename},
			{"SetShare", e.svc.SetShare(ctx, u, p.ID, "c@x.com", RoleView), tt.share},
			{"RemoveShare", e.svc.RemoveShare(ctx, u, p.ID, "c@x.com"), tt.share},
			{"SetTeamAccess", e.svc.SetTeamAccess(ctx, u, p.ID, RoleView), tt.team},
			{"Delete", e.svc.Delete(ctx, u, p.ID), tt.del},
			{"Restore", e.svc.Restore(ctx, u, p.ID, ""), tt.del},
		}
		for _, c := range checks {
			if !errors.Is(c.got, c.want) || (c.want == nil && c.got != nil) {
				t.Errorf("%v %s: err = %v, want %v", tt.role, c.op, c.got, c.want)
			}
		}
	}
}

func notFoundIfNone(r Role) error {
	if r == RoleNone {
		return ErrNotFound
	}
	return nil
}

func TestTrash(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, b := e.user(t, "owner@x.com"), e.user(t, "b@x.com")
	p := e.create(t, owner, "t")
	keep := e.create(t, owner, "keep")
	if err := e.svc.SetShare(ctx, owner, p.ID, b.Email, RoleEdit); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if ids := listIDs(t, e, owner, TabMine); len(ids) != 1 || ids[0] != keep.ID {
		t.Errorf("mine after delete = %v", ids)
	}
	if ids := listIDs(t, e, owner, TabTrash); len(ids) != 1 || ids[0] != p.ID {
		t.Errorf("trash = %v", ids)
	}
	if ids := listIDs(t, e, b, TabShared); len(ids) != 0 {
		t.Errorf("shared after delete = %v", ids)
	}
	if _, err := e.svc.Get(ctx, b, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("shared Get on trashed = %v", err)
	}
	if got, err := e.svc.Get(ctx, owner, p.ID); err != nil || got.DeletedAt == nil {
		t.Errorf("owner Get on trashed = %+v, %v", got, err)
	}
	if err := e.svc.Restore(ctx, owner, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	if ids := listIDs(t, e, owner, TabMine); len(ids) != 2 {
		t.Errorf("mine after restore = %v", ids)
	}
	if ids := listIDs(t, e, b, TabShared); len(ids) != 1 {
		t.Errorf("shared after restore = %v", ids)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	n, err := e.svc.PurgeTrash(ctx, e.clock.now())
	if err != nil || n != 0 {
		t.Errorf("purge at delete time = %d, %v", n, err)
	}
	e.clock.add(time.Hour)
	n, err = e.svc.PurgeTrash(ctx, e.clock.now())
	if err != nil || n != 1 {
		t.Fatalf("purge = %d, %v", n, err)
	}
	if _, err := e.svc.Get(ctx, owner, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get after purge = %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.dataDir, "pages", p.ID)); !os.IsNotExist(err) {
		t.Errorf("page folder still there: %v", err)
	}
	if _, err := os.Stat(e.svc.FileOnDisk(keep.ID, 1, "index.html")); err != nil {
		t.Errorf("kept page lost files: %v", err)
	}
}

func listIDs(t *testing.T, e *env, u auth.User, tab Tab) []string {
	t.Helper()
	ps, err := e.svc.List(context.Background(), u, ListFilter{Tab: tab})
	if err != nil {
		t.Fatalf("List %s: %v", tab, err)
	}
	ids := make([]string, len(ps))
	for i, p := range ps {
		ids[i] = p.ID
	}
	return ids
}

func TestList_Query(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p := e.create(t, owner, "Báo cáo Q4")
	e.create(t, owner, "Other")
	tests := []struct {
		q    string
		want int
	}{
		{"báo cáo", 1},
		{"BÁO CÁO", 1},
		{"Báo cáo", 1},
		{"q4", 1},
		{"", 2},
		{"missing", 0},
	}
	for _, tt := range tests {
		ps, err := e.svc.List(ctx, owner, ListFilter{Tab: TabMine, Query: tt.q})
		if err != nil || len(ps) != tt.want {
			t.Errorf("query %q: got %d, %v; want %d", tt.q, len(ps), err, tt.want)
		}
		if tt.want == 1 && ps[0].ID != p.ID {
			t.Errorf("query %q matched %q", tt.q, ps[0].Title)
		}
	}
	if _, err := e.svc.List(ctx, owner, ListFilter{Tab: "bogus"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("bogus tab err = %v", err)
	}
}

// The primary key is the backstop if two writers pass the base_version check.
func TestInsertVersion_PrimaryKeyConflict(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p := e.create(t, owner, "t")
	tx, err := e.svc.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	err = insertVersion(ctx, tx, p.ID, 1, owner.ID, 0, nil)
	var ce *ConflictError
	if !errors.As(err, &ce) || ce.Current != 1 {
		t.Errorf("err = %v, want ConflictError{1}", err)
	}
}

// A folder left by a crash before commit must not block the next version.
func TestNewVersion_StrayFolder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p := e.create(t, owner, "t")
	stray := e.svc.FileOnDisk(p.ID, 2, "stale.txt")
	if err := os.MkdirAll(filepath.Dir(stray), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stray, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("v2"), nil); err != nil {
		t.Fatalf("NewVersion: %v", err)
	}
	got, err := e.svc.ReadFiles(ctx, owner, p.ID, 2)
	if err != nil || !reflect.DeepEqual(paths(got), []string{"css/main style.css", "index.html"}) {
		t.Errorf("v2 files = %v, %v", paths(got), err)
	}
}

func TestTrashedPageRejectsWrites(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p := e.create(t, owner, "t")
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Rename(ctx, owner, p.ID, "new"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Rename on trashed = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("v2"), nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("NewVersion on trashed = %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(e.svc.versionDir(p.ID, 2)); !os.IsNotExist(err) {
		t.Errorf("version 2 folder left behind: %v", err)
	}
	var title string
	var cur int
	if err := e.svc.db.QueryRow(`SELECT title, current_version FROM pages WHERE id = ?`, p.ID).Scan(&title, &cur); err != nil || title != "t" || cur != 1 {
		t.Errorf("page changed: %q v%d %v", title, cur, err)
	}
}

// Purge between authorize and the write: the service's clock hook deletes the row.
func TestPurgedMidFlight(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	for name, write := range map[string]func(id string) error{
		"rename": func(id string) error { return e.svc.Rename(ctx, owner, id, "new") },
		"new version": func(id string) error {
			_, err := e.svc.NewVersion(ctx, owner, id, 1, site("v2"), nil)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			p := e.create(t, owner, "t")
			e.svc.now = func() time.Time {
				if _, err := e.svc.db.Exec(`DELETE FROM pages WHERE id = ?`, p.ID); err != nil {
					t.Fatal(err)
				}
				return e.clock.now()
			}
			defer func() { e.svc.now = e.clock.now }()
			if err := write(p.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("err = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestViewers(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, shared, gone, other := e.user(t, "owner@example.com"), e.user(t, "shared@example.com"),
		e.user(t, "gone@example.com"), e.user(t, "other@example.com")
	p := e.create(t, owner, "p")
	for _, u := range []auth.User{shared, gone} {
		if err := e.svc.SetShare(ctx, owner, p.ID, u.Email, RoleView); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.users.RemoveAllowed(ctx, gone.Email); err != nil {
		t.Fatal(err)
	}
	ids := func() []int64 {
		t.Helper()
		vs, err := e.svc.Viewers(ctx, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		var out []int64
		for _, v := range vs {
			out = append(out, v.ID)
		}
		return out
	}
	if got, want := ids(), []int64{owner.ID, shared.ID}; !reflect.DeepEqual(got, want) {
		t.Errorf("shares: got %v, want %v", got, want)
	}
	if err := e.svc.SetTeamAccess(ctx, owner, p.ID, RoleView); err != nil {
		t.Fatal(err)
	}
	if got, want := ids(), []int64{owner.ID, shared.ID, other.ID}; !reflect.DeepEqual(got, want) {
		t.Errorf("team: got %v, want %v", got, want)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if got := ids(); len(got) != 0 {
		t.Errorf("trashed: got %v", got)
	}
}
