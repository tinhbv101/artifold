package pages

import (
	"context"
	"reflect"
	"sort"
	"testing"
)

func TestOnNewVersionFiresForPlainPagesOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, editor := e.user(t, "owner@example.test"), e.user(t, "e@example.test")
	type call struct {
		id      string
		version int
		owner   int64
	}
	var got []call
	e.svc.OnNewVersion(func(id string, v int, o int64) { got = append(got, call{id, v, o}) })

	p := e.create(t, owner, "plain")
	if err := e.svc.SetShare(ctx, owner, p.ID, editor.Email, RoleEdit); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewVersion(ctx, editor, p.ID, 1, site("v2"), nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.RestoreVersion(ctx, editor, p.ID, 1); err != nil {
		t.Fatal(err)
	}
	want := []call{{p.ID, 1, owner.ID}, {p.ID, 2, owner.ID}, {p.ID, 3, owner.ID}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %+v, want %+v", got, want)
	}

	got = nil
	b, err := e.svc.Create(ctx, owner, "board", []File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, b.ID, 1, []File{{Path: "index.html", Data: []byte(boardShell + "v2")}}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, p.ID, 1, site("stale"), nil); err == nil {
		t.Fatal("stale NewVersion: want conflict")
	}
	if len(got) != 0 {
		t.Errorf("live or failed versions fired the hook: %+v", got)
	}
}

func TestOnNewLiveVersionFiresForLivePagesOnly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	var got []string
	e.svc.OnNewLiveVersion(func(_ context.Context, id string) { got = append(got, id) })
	e.create(t, owner, "plain")
	b, err := e.svc.Create(ctx, owner, "board", []File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.NewVersion(ctx, owner, b.ID, 1, []File{{Path: "index.html", Data: []byte(boardShell + "v2")}}, nil); err != nil {
		t.Fatal(err)
	}
	if want := []string{b.ID, b.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
}

func TestThumbTargets(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@example.test")
	plain := e.create(t, owner, "plain")
	if _, err := e.svc.NewVersion(ctx, owner, plain.ID, 1, site("v2"), nil); err != nil {
		t.Fatal(err)
	}
	board, err := e.svc.Create(ctx, owner, "board", []File{{Path: "index.html", Data: []byte(boardShell)}})
	if err != nil {
		t.Fatal(err)
	}
	trashed := e.create(t, owner, "trashed")
	if err := e.svc.Delete(ctx, owner, trashed.ID); err != nil {
		t.Fatal(err)
	}
	got, err := e.svc.ThumbTargets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []ThumbTarget{{ID: plain.ID, Version: 2, OwnerID: owner.ID}, {ID: board.ID, Version: 1, OwnerID: owner.ID, LiveKind: board.LiveKind}}
	sort.Slice(want, func(i, j int) bool { return want[i].ID < want[j].ID })
	if board.LiveKind == "" || !reflect.DeepEqual(got, want) {
		t.Errorf("ThumbTargets = %+v, want %+v", got, want)
	}
}
