package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"testing"

	"teampages/internal/pages"
)

func switchKind(e *httpEnv) Kind {
	k := Board
	k.Validate, k.Colls = nil, nil
	k.OwnerOnly = func(ops []Op) error {
		for _, o := range ops {
			if o.Coll == "settings" {
				return refuse(o.ID, "chỉ chủ trang")
			}
		}
		return nil
	}
	e.srv.Register(k)
	return k
}

func setPublic(v string) []Op {
	return []Op{{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":` + v + `}`)}}
}

func (e *httpEnv) setOwner(t *testing.T, id int64) {
	t.Helper()
	_, err := e.srv.store.db.Exec(`UPDATE pages SET owner_id = ? WHERE id = ?`, id, e.page.ID)
	must(t, err)
}

func (e *httpEnv) public(t *testing.T) string {
	t.Helper()
	_, recs, err := e.srv.store.Snapshot(context.Background(), e.page.ID)
	must(t, err)
	for _, r := range recs {
		if r.Coll == "settings" {
			return string(r.Data)
		}
	}
	return ""
}

func TestOwnerOnlyWriteThatPassedTheGuardIsRefusedAfterAHandover(t *testing.T) {
	e := newHTTPEnv(t)
	k := switchKind(e)
	ctx := context.Background()
	old := Author{ID: e.owner.ID, Name: "owner"}
	must(t, e.srv.guard(ctx, e.page.ID, k, old, setPublic("1")))
	e.setOwner(t, e.editor.ID)
	var refused *RefusedError
	if _, err := e.srv.lockedCommit(ctx, e.page.ID, old, setPublic("1"), k, MaxOps); !errors.As(err, &refused) {
		t.Fatalf("the old owner's late write: %v", err)
	}
	if got := e.public(t); got != "" {
		t.Errorf("settings = %s", got)
	}
}

func TestHandoverTurnsPublicDataOffInTheCallersTransaction(t *testing.T) {
	e := newHTTPEnv(t)
	switchKind(e)
	ctx := context.Background()
	if _, err := e.srv.write(ctx, e.page.ID, "board", Author{ID: e.owner.ID, Name: "owner"}, setPublic("1")); err != nil {
		t.Fatal(err)
	}
	seq, _ := e.srv.store.Seq(ctx, e.page.ID)
	var told []int64
	e.srv.OnCommit(func(_, _ string, a Author, res Result) { told = append(told, a.ID, res.Seq) })
	failed := errors.New("no")
	run := func(end error) error {
		return e.srv.Handover(ctx, func(off func(context.Context, *sql.Tx, []string) error) error {
			tx, err := e.srv.store.db.BeginTx(ctx, nil)
			must(t, err)
			defer tx.Rollback()
			must(t, off(ctx, tx, []string{e.page.ID}))
			if end != nil {
				return end
			}
			return tx.Commit()
		})
	}
	if err := run(failed); !errors.Is(err, failed) || e.public(t) != `{"public":1}` || len(told) != 0 {
		t.Fatalf("a failed handover: %v %s %v", err, e.public(t), told)
	}
	must(t, run(nil))
	if got := e.public(t); got != `{}` {
		t.Errorf("settings = %s", got)
	}
	if len(told) != 2 || told[0] != 0 || told[1] != seq+1 {
		t.Errorf("told = %v, want the system at seq %d", told, seq+1)
	}
	must(t, run(nil))
	if len(told) != 2 {
		t.Errorf("a page with public data off was written again: %v", told)
	}
}

func TestSeedPagesKeepsWhatOnlyTheOldOwnerMayWrite(t *testing.T) {
	e := newHTTPEnv(t)
	k := switchKind(e)
	k.SeedFile = "seed.json"
	k.ParseSeed = func(b []byte) ([]Op, error) { return setPublic("1"), nil }
	e.srv.Register(k)
	ctx := context.Background()
	must(t, e.srv.SeedPages(ctx, []string{e.page.ID, "khong-co"}))
	e.setOwner(t, e.editor.ID)
	if got := e.public(t); got != `{"public":1}` {
		t.Errorf("settings = %q", got)
	}
}

func TestOldOwnersStreamAndTokenFollowTheirNewRole(t *testing.T) {
	for _, keep := range []pages.Role{pages.RoleEdit, pages.RoleView, pages.RoleNone} {
		t.Run(keep.String(), func(t *testing.T) {
			e := newHTTPEnv(t)
			switchKind(e)
			e.ps.SetLive(e.srv)
			ctx := context.Background()
			c, hello := e.stream(t, e.liveTok(e.page.ID, e.owner.ID), 0)
			if !hello.Me.Owner {
				t.Fatal("the owner is not told so")
			}
			req := pages.HandoverRequest{IDs: []string{e.page.ID}, To: e.viewer.Email, Keep: keep}
			plan, err := e.ps.PlanHandover(ctx, e.owner, req)
			must(t, err)
			req.Confirm = plan.Hash
			_, err = e.ps.HandOver(ctx, e.owner, req)
			must(t, err)
			c.waitClosed(t)
			status, again := e.openStream(t, e.liveTok(e.page.ID, e.owner.ID), 0)
			if keep == pages.RoleNone {
				if status == 200 {
					t.Error("an old token still opens the page")
				}
			} else {
				var h helloMsg
				must(t, json.Unmarshal(again.next(t, "hello"), &h))
				if h.Me.Owner || h.Me.CanEdit != (keep == pages.RoleEdit) {
					t.Errorf("hello = %+v", h.Me)
				}
			}
			a := Author{ID: e.owner.ID, Name: "owner"}
			if _, err := e.srv.write(ctx, e.page.ID, "board", a, setPublic("1")); err == nil {
				t.Error("the old owner still writes what only the owner may")
			}
			p, err := e.ps.Access(ctx, e.owner.ID, e.page.ID)
			if keep == pages.RoleNone && !errors.Is(err, pages.ErrNotFound) || keep != pages.RoleNone && (err != nil || p.MyRole != keep) {
				t.Errorf("access = %v %v, want %v", p.MyRole, err, keep)
			}
		})
	}
}
