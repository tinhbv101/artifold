package live

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestViewOnlyGuestCannotSuggest(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	k := e.srv.kinds["board"]
	k.ViewerWrites = true
	e.srv.kinds["board"] = k
	exp := e.clock.now().Add(time.Hour)
	must(t, e.ps.InviteGuest(ctx, e.owner, e.page.ID, "view@out.test", "view", exp))
	must(t, e.ps.InviteGuest(ctx, e.owner, e.page.ID, "comment@out.test", "comment", exp))
	op := `{"ops":[{"op":"set","coll":"el","id":"a","data":{}}]}`
	for _, tt := range []struct {
		email   string
		suggest bool
		status  int
	}{{"view@out.test", false, 403}, {"comment@out.test", true, 200}} {
		g, err := e.users.UpsertUser(ctx, tt.email, "Khách", "")
		must(t, err)
		status, raw := e.openStreamRaw(t, e.memberTok(e.page.ID, g.ID))
		if status != 200 {
			t.Fatalf("%s stream %d", tt.email, status)
		}
		var h struct {
			LiveToken string
			Me        struct{ CanEdit, CanSuggest bool }
		}
		must(t, json.Unmarshal(raw, &h))
		if h.Me.CanEdit || h.Me.CanSuggest != tt.suggest {
			t.Errorf("%s hello = %+v", tt.email, h.Me)
		}
		if status, body := e.post(t, h.LiveToken, "ops", op); status != tt.status {
			t.Errorf("%s ops = %d %s, want %d", tt.email, status, body, tt.status)
		}
	}
}

func TestGuestHasNoTeamLibrary(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	must(t, e.ps.InviteGuest(ctx, e.owner, e.page.ID, "edit@out.test", "edit", e.clock.now().Add(time.Hour)))
	g, err := e.users.UpsertUser(ctx, "edit@out.test", "Khách", "")
	must(t, err)
	_, h := e.stream(t, e.memberTok(e.page.ID, g.ID), 0)
	if st, body := e.post(t, h.LiveToken, "library", libBody("x", libShapes)); st != 403 {
		t.Errorf("guest library add = %d %s", st, body)
	}
}

func TestLiveWritesRespectOwnerQuota(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	_, h := e.stream(t, e.memberTok(e.page.ID, e.editor.ID), 0)
	set := `{"ops":[{"op":"set","coll":"el","id":"a","data":{"x":1}}]}`
	if st, body := e.post(t, h.LiveToken, "ops", set); st != 200 {
		t.Fatalf("under quota = %d %s", st, body)
	}
	must(t, e.ps.SetQuota(ctx, admin, e.owner.ID, 1))
	if st, body := e.post(t, h.LiveToken, "ops", `{"ops":[{"op":"set","coll":"el","id":"b","data":{"x":2}}]}`); st != 413 || !strings.Contains(body, "dung lượng") {
		t.Errorf("over quota set = %d %s", st, body)
	}
	if st, body := e.post(t, h.LiveToken, "ops", `{"ops":[{"op":"delete","coll":"el","id":"a"}]}`); st != 200 {
		t.Errorf("delete over quota = %d %s", st, body)
	}
}

func TestBulkLiveWritesRespectOwnerQuota(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	admin := e.user(t, "admin@example.com")
	must(t, e.ps.SetQuota(ctx, admin, e.owner.ID, 1))
	set := []Op{{Op: "set", Coll: "elements", ID: "a", Data: []byte(`{"type":"note"}`)}}
	if _, err := e.srv.Write(ctx, e.editor.ID, e.page.ID, set); !errors.Is(err, ErrLimit) {
		t.Errorf("Write over quota = %v", err)
	}
	_, err := e.srv.Update(ctx, e.editor.ID, e.page.ID, "board", 10, func(int64, []Record) ([]Op, error) { return set, nil })
	if !errors.Is(err, ErrLimit) {
		t.Errorf("Update over quota = %v", err)
	}
	if _, err := e.srv.EditAsSystem(ctx, e.page.ID, "board", 10, func(int64, []Record) ([]Op, error) { return set, nil }); err != nil {
		t.Errorf("system edit over quota = %v", err)
	}
}

func TestGuestGetsNoForgeStatus(t *testing.T) {
	e := newHTTPEnv(t)
	ctx := context.Background()
	called := false
	e.srv.OnForge(func(context.Context, int64, string, *http.Request) (int, any) {
		called = true
		return 200, map[string]any{}
	})
	must(t, e.ps.InviteGuest(ctx, e.owner, e.page.ID, "edit@out.test", "edit", e.clock.now().Add(time.Hour)))
	g, err := e.users.UpsertUser(ctx, "edit@out.test", "Khách", "")
	must(t, err)
	res, err := http.Get(e.url + "/t/" + e.memberTok(e.page.ID, g.ID) + "/_live/forge")
	must(t, err)
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden || called {
		t.Errorf("guest forge = %d, called %v", res.StatusCode, called)
	}
}
