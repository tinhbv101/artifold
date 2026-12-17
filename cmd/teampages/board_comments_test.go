package main

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"teampages/internal/live"
	"teampages/internal/pages"
)

func TestBoardCommentNotifications(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	owner, ed, other := mustUser(t, a, "owner@example.com"), mustUser(t, a, "ed@example.com"), mustUser(t, a, "other@example.com")
	p, err := a.pages.Create(ctx, owner, "B", []pages.File{{Path: "index.html", Data: []byte(`<script src="_rt/whiteboard@1.js"></script>`)}})
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{ed.Email, other.Email} {
		if err := a.pages.SetShare(ctx, owner, p.ID, u, pages.RoleEdit); err != nil {
			t.Fatal(err)
		}
	}
	write := func(uid int64, id, data string) {
		t.Helper()
		if _, err := a.liveSrv.Write(ctx, uid, p.ID, []live.Op{{Op: "set", Coll: "comments", ID: id, Data: json.RawMessage(data)}}); err != nil {
			t.Fatal(err)
		}
	}
	notes := func(uid int64) string {
		list, err := a.notify.List(ctx, uid, 0, 10)
		if err != nil {
			t.Fatal(err)
		}
		var s []string
		for _, n := range list {
			if n.Kind != "share" {
				s = append(s, n.Kind+":"+n.Ref)
			}
		}
		return fmt.Sprint(s)
	}
	wait := func(uid int64, want string) {
		t.Helper()
		for i := 0; notes(uid) != want && i < 500; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		if got := notes(uid); got != want {
			t.Errorf("user %d notes = %s, want %s", uid, got, want)
		}
	}
	write(ed.ID, "c1", `{"x":10,"y":20,"text":"Xem giúp"}`)
	wait(owner.ID, "[comment:tc1]")
	write(other.ID, "r1", `{"parent":"c1","text":"@owner đồng ý"}`)
	wait(ed.ID, "[reply:tc1]")
	wait(owner.ID, "[mention:tc1 comment:tc1]")
}
