package pages

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"
)

const boardShell = `<!DOCTYPE html><script src="/_rt/whiteboard@1.js"></script>`

func TestLiveKindDetection(t *testing.T) {
	cases := []struct {
		name  string
		files []File
		want  string
	}{
		{"shell", []File{{Path: "index.html", Data: []byte(boardShell)}}, "board"},
		{"plain", site("hello"), ""},
		{"nested", []File{{Path: "index.html", Data: []byte("x")}, {Path: "sub/index.html", Data: []byte(boardShell)}}, ""},
	}
	for _, c := range cases {
		if got := LiveKind(c.files, testMarkers); got != c.want {
			t.Errorf("%s: LiveKind = %q, want %q", c.name, got, c.want)
		}
	}
	// An empty marker matches nothing, so "a" (sorted first) must not claim every page.
	if got := LiveKind(site("hello"), map[string]string{"a": "", "board": "_rt/whiteboard@1.js"}); got != "" {
		t.Errorf("empty marker: LiveKind = %q", got)
	}
}

func TestNewVersionUpdatesLiveKind(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, err := e.svc.Create(ctx, owner, "b", []File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil || p.LiveKind != "board" {
		t.Fatalf("Create = %+v, %v", p, err)
	}
	p, err = e.svc.NewVersion(ctx, owner, p.ID, 1, site("plain"), nil)
	if err != nil || p.LiveKind != "" {
		t.Fatalf("plain version = %q, %v", p.LiveKind, err)
	}
	p, err = e.svc.RestoreVersion(ctx, owner, p.ID, 1)
	if err != nil || p.LiveKind != "board" {
		t.Fatalf("restore = %q, %v", p.LiveKind, err)
	}
	ps, err := e.svc.List(ctx, owner, ListFilter{Tab: TabMine})
	if err != nil || len(ps) != 1 || ps[0].LiveKind != "board" {
		t.Errorf("List = %+v, %v", ps, err)
	}
}

func TestAccessByUserID(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer, editor, teammate, stranger := e.user(t, "owner@x.com"), e.user(t, "v@x.com"),
		e.user(t, "e@x.com"), e.user(t, "t@x.com"), e.user(t, "s@x.com")
	p := e.create(t, owner, "t")
	team := e.create(t, owner, "team")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(e.svc.SetShare(ctx, owner, p.ID, viewer.Email, RoleView))
	must(e.svc.SetShare(ctx, owner, p.ID, editor.Email, RoleEdit))
	must(e.svc.SetTeamAccess(ctx, owner, team.ID, RoleEdit))

	for _, c := range []struct {
		uid  int64
		page string
		want Role
	}{
		{owner.ID, p.ID, RoleOwner}, {viewer.ID, p.ID, RoleView}, {editor.ID, p.ID, RoleEdit}, {teammate.ID, team.ID, RoleEdit},
	} {
		got, err := e.svc.Access(ctx, c.uid, c.page)
		if err != nil || got.MyRole != c.want || got.ID != c.page {
			t.Errorf("Access(%d, %s) = %v, %v; want %v", c.uid, c.page, got.MyRole, err, c.want)
		}
	}
	if _, err := e.svc.Access(ctx, stranger.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger err = %v", err)
	}
	if _, err := e.svc.Access(ctx, 9999, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown user err = %v", err)
	}
	must(e.svc.Delete(ctx, owner, p.ID))
	if _, err := e.svc.Access(ctx, editor.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("trashed editor err = %v", err)
	}
	if _, err := e.svc.Access(ctx, owner.ID, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("trashed owner err = %v", err)
	}
	must(e.users.RemoveAllowed(ctx, teammate.Email))
	if _, err := e.svc.Access(ctx, teammate.ID, team.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("de-whitelisted teammate err = %v", err)
	}
}

func TestOnAccessChangeFires(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, b := e.user(t, "owner@x.com"), e.user(t, "b@x.com")
	p := e.create(t, owner, "t")
	var got []string
	e.svc.OnAccessChange(func(id string) { got = append(got, id) })

	steps := []struct {
		name string
		do   func() error
	}{
		{"SetShare", func() error { return e.svc.SetShare(ctx, owner, p.ID, b.Email, RoleEdit) }},
		{"RemoveShare", func() error { return e.svc.RemoveShare(ctx, owner, p.ID, b.Email) }},
		{"SetTeamAccess", func() error { return e.svc.SetTeamAccess(ctx, owner, p.ID, RoleView) }},
		{"NewVersion", func() error { _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("v2"), nil); return err }},
		{"DisablePublicLink", func() error { return e.svc.DisablePublicLink(ctx, owner, p.ID) }},
		{"Delete", func() error { return e.svc.Delete(ctx, owner, p.ID) }},
		{"PurgeTrash", func() error {
			e.clock.add(time.Hour)
			n, err := e.svc.PurgeTrash(ctx, e.clock.now())
			if err == nil && n != 1 {
				t.Errorf("purged %d", n)
			}
			return err
		}},
	}
	for _, s := range steps {
		got = nil
		if err := s.do(); err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		if !reflect.DeepEqual(got, []string{p.ID}) {
			t.Errorf("%s fired %v", s.name, got)
		}
	}
	// A refused mutation must not fire.
	got = nil
	q := e.create(t, owner, "q")
	if err := e.svc.SetShare(ctx, b, q.ID, b.Email, RoleEdit); err == nil {
		t.Fatal("non-owner SetShare succeeded")
	}
	if len(got) != 0 {
		t.Errorf("refused SetShare fired %v", got)
	}
}

func TestPublicLiveKind(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p, err := e.svc.Create(ctx, owner, "b", []File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicLiveKind(ctx, p.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("no link: err = %v", err)
	}
	if _, err := e.svc.EnablePublicLink(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	gen, _ := e.svc.PublicLinkGen(ctx, p.ID)
	if k, err := e.svc.PublicLiveKind(ctx, p.ID, gen); err != nil || k != "board" {
		t.Errorf("link on = %q, %v", k, err)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.PublicLiveKind(ctx, p.ID, gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("trashed: err = %v", err)
	}
	if _, err := e.svc.PublicLiveKind(ctx, "missing", gen); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing: err = %v", err)
	}
}
