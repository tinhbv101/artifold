package pages

import (
	"context"
	"errors"
	"testing"
	"time"

	"teampages/internal/auth"
)

func TestListVersions(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, editor, other := e.user(t, "owner@x.com"), e.user(t, "ed@x.com"), e.user(t, "other@x.com")
	p := e.create(t, owner, "t")
	if err := e.svc.SetShare(ctx, owner, p.ID, editor.Email, RoleEdit); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	if _, err := e.svc.NewVersion(ctx, editor, p.ID, 1, site("v2 longer"), nil); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.ListVersions(ctx, owner, p.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("ListVersions = %+v, %v", got, err)
	}
	if got[0].Number != 2 || got[0].AuthorEmail != "ed@x.com" || !got[0].CreatedAt.Equal(e.clock.now()) || got[0].SizeBytes != int64(len("v2 longer")+len("body{}")) {
		t.Errorf("newest = %+v", got[0])
	}
	if got[1].Number != 1 || got[1].AuthorEmail != "owner@x.com" {
		t.Errorf("oldest = %+v", got[1])
	}
	if _, err := e.svc.ListVersions(ctx, other, p.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranger err = %v", err)
	}
}

func TestRestoreVersion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, viewer := e.user(t, "owner@x.com"), e.user(t, "v@x.com")
	p := e.create(t, owner, "t")
	if err := e.svc.SetShare(ctx, owner, p.ID, viewer.Email, RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, []File{{Path: "index.html", Data: []byte("v2")}}, nil); err != nil {
		t.Fatal(err)
	}

	got, err := e.svc.RestoreVersion(ctx, owner, p.ID, 1)
	if err != nil || got.CurrentVersion != 3 {
		t.Fatalf("RestoreVersion = %+v, %v", got, err)
	}
	files, err := e.svc.ReadFiles(ctx, owner, p.ID, 3)
	if err != nil || len(files) != 2 || string(fileData(files, "index.html")) != "v1" || string(fileData(files, "css/main style.css")) != "body{}" {
		t.Errorf("restored files = %+v, %v", files, err)
	}

	tests := []struct {
		name    string
		u       auth.User
		version int
		want    error
	}{
		{"viewer", viewer, 1, ErrForbidden},
		{"missing version", owner, 9, ErrNotFound},
		{"zero version", owner, 0, ErrNotFound},
	}
	for _, tt := range tests {
		if _, err := e.svc.RestoreVersion(ctx, tt.u, p.ID, tt.version); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
}

func fileData(files []File, path string) []byte {
	for _, f := range files {
		if f.Path == path {
			return f.Data
		}
	}
	return nil
}

func TestTrashedPageRejectsNewFeatures(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	p := e.create(t, owner, "t")
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("v2"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RestoreVersion(ctx, owner, p.ID, 2); !errors.Is(err, ErrInvalid) {
		t.Errorf("restore current version err = %v", err)
	}
	if err := e.svc.Pin(ctx, owner, p.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.Get(ctx, owner, p.ID); got.Pinned {
		t.Error("trash kept the pin")
	}
	if _, err := e.svc.RestoreVersion(ctx, owner, p.ID, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("restore on trashed err = %v", err)
	}
	if _, err := e.svc.AddComment(ctx, owner, p.ID, "hi"); !errors.Is(err, ErrNotFound) {
		t.Errorf("comment on trashed err = %v", err)
	}
	if err := e.svc.Pin(ctx, owner, p.ID, true); !errors.Is(err, ErrNotFound) {
		t.Errorf("pin on trashed err = %v", err)
	}
}
