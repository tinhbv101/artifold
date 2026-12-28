package timelog

import (
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
	"teampages/internal/workload"
)

func (e *env) handOver(actor auth.User, req pages.HandoverRequest) pages.Handover {
	e.Helper()
	req.Keep = pages.RoleEdit
	plan, err := e.ps.PlanHandover(ctx, actor, req)
	e.must(err)
	req.Confirm = plan.Hash
	h, err := e.ps.HandOver(ctx, actor, req)
	e.must(err)
	return h
}

func (e *env) sees(what string, owner auth.User, board string, want workload.Hours, notes string) {
	e.Helper()
	r, err := e.Board(ctx, owner, board, "")
	e.must(err)
	var got []string
	for _, p := range r.People {
		for _, x := range p.Entries {
			got = append(got, x.Note)
		}
	}
	if r.Total != want || strings.Join(got, " ") != notes {
		e.Errorf("%s: the board shows %v %q, want %v %q", what, r.Total, got, want, notes)
	}
	v, err := e.load.View(ctx, owner, workload.Query{Board: board})
	e.must(err)
	var sum workload.Hours
	for _, row := range v.Rows {
		for _, c := range row.Cells {
			sum += c.Logged
		}
	}
	if sum != want {
		e.Errorf("%s: the workload shows %v, want %v", what, sum, want)
	}
}

func TestAnAdministratorsHandoverSealsPastHours(t *testing.T) {
	for _, to := range []string{"admin", "chi"} {
		t.Run(to, func(t *testing.T) {
			e := newEnv(t)
			people := map[string]auth.User{"admin": e.user("admin"), "chi": e.user("chi")}
			an, binh, dung := e.user("an"), e.user("binh"), e.user("dung")
			board, binned := e.board(an, "B", `"title":"Việc"`), e.board(an, "Cũ", `"title":"Việc"`)
			for _, id := range []string{board, binned} {
				e.share(an, id, binh, pages.RoleEdit)
			}
			past := e.add(binh, board, "k0", 3, "", "cũ")
			e.add(binh, binned, "k0", 2, "", "rác")
			_, err := e.Start(ctx, binh, board, "k0")
			e.must(err)
			e.must(e.ps.Delete(ctx, an, binned))

			next := people[to]
			e.handOver(people["admin"], pages.HandoverRequest{From: an.ID, To: next.Email})
			e.must(e.ps.Restore(ctx, next, binned, ""))
			e.sees("right after", next, board, 0, "")
			e.sees("a page restored from the trash", next, binned, 0, "")

			e.now = e.now.Add(time.Hour)
			_, err = e.Stop(ctx, binh, "", 0, "đồng hồ")
			e.must(err)
			note := "cũ, sửa"
			e.must(e.change(binh, past.ID, Patch{Note: &note}))
			e.sees("a clock from before and a changed entry", next, board, 0, "")
			e.add(binh, board, "k0", 0.5, "", "mới")
			e.sees("new hours", next, board, 50, "mới")
			e.now = e.now.Add(time.Minute)
			_, err = e.Start(ctx, binh, board, "k0")
			e.must(err)
			_, err = e.Stop(ctx, binh, "", 0.25, "sau")
			e.must(err)

			e.handOver(next, pages.HandoverRequest{IDs: []string{board}, To: dung.Email})
			e.sees("a later owner", dung, board, 75, "sau mới")
			if w := e.week(binh, ""); w.Total != 675 || len(w.Entries) != 5 {
				t.Errorf("the person's own week = %+v", w)
			}
			if c, err := e.Card(ctx, binh, board, "k0"); err != nil || c.Total != 475 {
				t.Errorf("the person's own card = %+v %v", c, err)
			}
		})
	}
}

func TestAnOwnersHandoverSealsNothing(t *testing.T) {
	e := newEnv(t)
	admin, binh, chi := e.user("admin"), e.user("binh"), e.user("chi")
	for name, req := range map[string]pages.HandoverRequest{"chosen pages": {}, "all pages of the administrator": {From: admin.ID}} {
		board := e.board(admin, "B", `"title":"Việc"`)
		e.share(admin, board, binh, pages.RoleEdit)
		e.add(binh, board, "k0", 1, "", "cũ")
		_, err := e.Start(ctx, binh, board, "k0")
		e.must(err)
		req.To = chi.Email
		if req.From == 0 {
			req.IDs = []string{board}
		}
		e.handOver(admin, req)
		e.now = e.now.Add(time.Minute)
		_, err = e.Stop(ctx, binh, "", 0.25, "đồng hồ")
		e.must(err)
		e.sees(name, chi, board, 125, "đồng hồ cũ")
	}
}

func TestABoardThatBecameAnOrdinaryPageNoLongerCounts(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an"), e.user("binh")
	board := e.board(an, "B", `"title":"Việc"`)
	e.share(an, board, binh, pages.RoleEdit)
	e.add(binh, board, "k0", 1, "", "")
	e.sees("a board", an, board, 100, "")
	_, err := e.db.Exec(`UPDATE pages SET live_kind = '' WHERE id = ?`, board)
	e.must(err)
	_, err = e.Board(ctx, an, board, "")
	e.refused("the report", err, pages.ErrNotFound)
	v, err := e.load.View(ctx, an, workload.Query{})
	e.must(err)
	for _, r := range v.Rows {
		for _, c := range r.Cells {
			if c.Logged != 0 {
				t.Errorf("the workload still counts %v of %s", c.Logged, r.Name)
			}
		}
	}
}
