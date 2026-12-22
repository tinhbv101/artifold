package live

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

func guardedBoard(seen *[]int64) Kind {
	k := Board
	k.Validate, k.Colls = nil, nil
	k.Guard = func(ops []Op, canView func(uid int64) (bool, error)) error {
		for _, o := range ops {
			var d struct{ Who int64 }
			if json.Unmarshal(o.Data, &d) != nil || d.Who == 0 {
				continue
			}
			*seen = append(*seen, d.Who)
			ok, err := canView(d.Who)
			if err != nil {
				return err
			}
			if !ok {
				return refuse(o.ID, "không xem được trang")
			}
		}
		return nil
	}
	return k
}

func TestGuardRunsOutsideTheStoreForBrowserAndAPIWrites(t *testing.T) {
	e := newHTTPEnv(t)
	var seen []int64
	e.srv.Register(guardedBoard(&seen))
	stranger := e.user(t, "stranger@example.com")
	owner := Author{ID: e.owner.ID, Name: "owner"}
	ctx := context.Background()
	who := func(id int64) json.RawMessage { b, _ := json.Marshal(map[string]int64{"who": id}); return b }

	if _, err := e.srv.write(ctx, e.page.ID, "board", owner, []Op{{Op: "set", Coll: "el", ID: "a", Data: who(e.viewer.ID)}}); err != nil {
		t.Fatalf("viewer allowed: %v", err)
	}
	_, err := e.srv.write(ctx, e.page.ID, "board", owner, []Op{{Op: "set", Coll: "el", ID: "b", Data: who(stranger.ID)}})
	var refused *RefusedError
	if !errors.As(err, &refused) || refused.IDs[0] != "b" {
		t.Fatalf("stranger = %v, want refused b", err)
	}
	_, err = e.srv.Update(ctx, e.owner.ID, e.page.ID, "board", MaxOps, func(int64, []Record) ([]Op, error) {
		return []Op{{Op: "set", Coll: "el", ID: "c", Data: who(stranger.ID)}}, nil
	})
	if !errors.As(err, &refused) {
		t.Fatalf("api stranger = %v, want refused", err)
	}
	n := len(seen)
	if _, err := e.srv.EditAsSystem(ctx, e.page.ID, "board", MaxOps, func(int64, []Record) ([]Op, error) {
		return []Op{{Op: "set", Coll: "el", ID: "d", Data: who(stranger.ID)}}, nil
	}); err != nil || len(seen) != n {
		t.Fatalf("system edit guarded: %v, seen %v", err, seen)
	}
}

func TestRestoreRunsTheKindGuards(t *testing.T) {
	e := newHTTPEnv(t)
	var seen []int64
	k := guardedBoard(&seen)
	k.OwnerOnly = func(ops []Op) error {
		for _, o := range ops {
			if o.Coll == "lock" {
				return refuse(o.ID, "chỉ chủ trang")
			}
		}
		return nil
	}
	e.srv.Register(k)
	ctx := context.Background()
	stranger := e.user(t, "stranger@example.com")
	owner, editor := Author{ID: e.owner.ID, Name: "owner"}, Author{ID: e.viewer.ID, Name: "viewer"}
	raw := func(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
	if _, err := e.srv.write(ctx, e.page.ID, "board", owner, []Op{{Op: "set", Coll: "lock", ID: "x", Data: raw(map[string]int{"v": 2})}}); err != nil {
		t.Fatal(err)
	}
	old := []Record{{Coll: "lock", ID: "x", Data: raw(map[string]int{"v": 1})}, {Coll: "el", ID: "a", Data: raw(map[string]int64{"who": e.owner.ID})}}
	if _, err := e.srv.restoreTo(ctx, e.page.ID, k, editor, old); err != nil {
		t.Fatalf("editor restore: %v", err)
	}
	v, err := e.srv.View(ctx, e.owner.ID, e.page.ID, "board")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range v.Records {
		got[r.Coll+"/"+r.ID] = string(r.Data)
	}
	if got["lock/x"] != `{"v":2}` || got["el/a"] == "" {
		t.Fatalf("a non-owner restore must keep owner-only records and restore the rest: %v", got)
	}
	if _, err := e.srv.restoreTo(ctx, e.page.ID, k, owner, old); err != nil {
		t.Fatal(err)
	}
	bad := append(old, Record{Coll: "el", ID: "s", Data: raw(map[string]int64{"who": stranger.ID})})
	var refused *RefusedError
	if _, err := e.srv.restoreTo(ctx, e.page.ID, k, owner, bad); !errors.As(err, &refused) {
		t.Fatalf("restore assigning a stranger = %v, want refused", err)
	}
}

func TestProtectedReadsCommittedRecordsAndLetsTheOwnerPass(t *testing.T) {
	e := newHTTPEnv(t)
	k := Board
	k.Validate, k.Colls = nil, nil
	k.Protected = func(uid int64, read func(coll string) ([]Record, error), ops []Op) error {
		locks, err := read("lock")
		if err != nil {
			return err
		}
		for _, o := range ops {
			if o.Coll == "el" && len(locks) > 0 {
				return refuse(o.ID, "vùng được bảo vệ")
			}
		}
		return nil
	}
	e.srv.Register(k)
	ctx := context.Background()
	owner, editor := Author{ID: e.owner.ID, Name: "owner"}, Author{ID: e.viewer.ID, Name: "viewer"}
	el := []Op{{Op: "set", Coll: "el", ID: "a", Data: json.RawMessage(`{"v":1}`)}}
	if _, err := e.srv.write(ctx, e.page.ID, "board", editor, el); err != nil {
		t.Fatalf("no lock yet: %v", err)
	}
	if _, err := e.srv.write(ctx, e.page.ID, "board", owner, []Op{{Op: "set", Coll: "lock", ID: "x", Data: json.RawMessage(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	var refused *RefusedError
	if _, err := e.srv.write(ctx, e.page.ID, "board", editor, el); !errors.As(err, &refused) || refused.IDs[0] != "a" {
		t.Fatalf("editor = %v, want refused", err)
	}
	if _, err := e.srv.write(ctx, e.page.ID, "board", owner, el); err != nil {
		t.Fatalf("owner = %v", err)
	}
}

func TestProtectedRunsUnderTheWriteLock(t *testing.T) {
	e := newHTTPEnv(t)
	k := Board
	k.Validate, k.Colls = nil, nil
	calls, unlocked := 0, 0
	k.Protected = func(uid int64, read func(coll string) ([]Record, error), ops []Op) error {
		calls++
		if e.srv.writeMu.TryLock() {
			unlocked++
			e.srv.writeMu.Unlock()
		}
		return nil
	}
	e.srv.Register(k)
	ctx := context.Background()
	editor := Author{ID: e.editor.ID, Name: "editor"}
	if _, err := e.srv.write(ctx, e.page.ID, "board", editor, []Op{{Op: "set", Coll: "el", ID: "a", Data: json.RawMessage(`{}`)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.Update(ctx, e.editor.ID, e.page.ID, "board", MaxOps, func(int64, []Record) ([]Op, error) {
		return []Op{{Op: "set", Coll: "el", ID: "b", Data: json.RawMessage(`{}`)}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if calls == 0 || unlocked != 0 {
		t.Fatalf("Protected ran %d times, %d outside the write lock", calls, unlocked)
	}
}
