package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/pages"
)

func TestNotificationsWiring(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	newUser := func(email string) auth.User {
		if err := a.store.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := a.store.UpsertUser(ctx, email, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	owner, v := newUser("owner@example.com"), newUser("v@example.com")
	p, err := a.pages.Create(ctx, owner, "D", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/design@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.liveSrv.SeedIfEmpty(ctx, design.Kind, p.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := a.pages.SetShare(ctx, owner, p.ID, v.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	// A role change is not new access.
	if err := a.pages.SetShare(ctx, owner, p.ID, v.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := a.pages.SetShare(ctx, owner, p.ID, v.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	c, err := a.pages.AddComment(ctx, v, p.ID, "hi")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.liveSrv.Update(ctx, v.ID, p.ID, design.Kind.Name, 1, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "comments", ID: "k1", Data: json.RawMessage(`{"board":"a1","x":0,"y":0,"text":"x"}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	notes := func(uid int64) string {
		list, err := a.notify.List(ctx, uid, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, n := range list {
			s = append(s, n.Kind+":"+n.Ref)
		}
		return fmt.Sprint(s)
	}
	if got := notes(v.ID); got != "[share:]" {
		t.Errorf("viewer notes = %s", got)
	}
	want := fmt.Sprintf("[comment:tk1 comment:c%d]", c.ID)
	// Design comments notify off the write lock, so wait for the insert.
	for i := 0; notes(owner.ID) != want && i < 500; i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if got := notes(owner.ID); got != want {
		t.Errorf("owner notes = %s, want %s", got, want)
	}
}
