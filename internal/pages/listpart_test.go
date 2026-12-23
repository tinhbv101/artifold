package pages

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"teampages/internal/auth"
)

func (e *env) walk(t *testing.T, u auth.User, f ListFilter, p Part, between func(part int)) []string {
	t.Helper()
	var out []string
	for i := 1; ; i++ {
		ps, next, err := e.svc.ListPart(context.Background(), u, f, p)
		if err != nil {
			t.Fatal(err)
		}
		if len(ps) == 0 || len(ps) > p.Limit || next != "" && len(ps) != p.Limit {
			t.Fatalf("part %d has %d pages, next %q", i, len(ps), next)
		}
		out = append(out, ids(ps)...)
		if next == "" {
			return out
		}
		p.After = next
		if between != nil {
			between(i)
		}
	}
}

func TestListPartsJoinIntoTheWholeList(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	var made []string
	for i := range 11 {
		made = append(made, e.create(t, owner, fmt.Sprintf("Báo cáo %d", i)).ID)
		if i%3 == 0 {
			e.clock.add(time.Minute)
		}
	}
	for _, i := range []int{1, 2, 8} {
		if err := e.svc.Pin(ctx, owner, made[i], true); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []ListFilter{{Tab: TabMine}, {Tab: TabAll, Kind: "plain"}, {Tab: TabMine, Query: "báo cáo"}} {
		all, err := e.svc.List(ctx, owner, f)
		if err != nil || len(all) != len(made) {
			t.Fatalf("%+v: whole list = %d pages, %v", f, len(all), err)
		}
		for _, n := range []int{1, 2, 4, 11, 50} {
			if got := e.walk(t, owner, f, Part{Limit: n}, nil); !slices.Equal(got, ids(all)) {
				t.Errorf("%+v by %d = %v, want %v", f, n, got, ids(all))
			}
		}
	}
	byTime := e.walk(t, owner, ListFilter{Tab: TabMine}, Part{Limit: 4, IgnorePins: true}, nil)
	all, _, err := e.svc.ListPart(ctx, owner, ListFilter{Tab: TabMine}, Part{IgnorePins: true})
	if err != nil || !slices.Equal(byTime, ids(all)) || !slices.IsSortedFunc(all, func(a, b Page) int { return b.UpdatedAt.Compare(a.UpdatedAt) }) {
		t.Errorf("without pins first = %v, whole %v, %v", byTime, ids(all), err)
	}
}

func TestListPartsStayInOrderWhilePagesChange(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner@x.com")
	var made []string
	for i := range 9 {
		made = append(made, e.create(t, owner, fmt.Sprintf("Báo cáo %d", i)).ID)
		e.clock.add(time.Minute)
	}
	newest := slices.Clone(made)
	slices.Reverse(newest)
	got := e.walk(t, owner, ListFilter{Tab: TabMine}, Part{Limit: 3}, func(part int) {
		if part != 1 {
			return
		}
		e.create(t, owner, "Trang mới")
		if err := errors.Join(e.svc.Rename(ctx, owner, newest[1], "Đổi tên"), e.svc.Pin(ctx, owner, newest[0], true), e.svc.Delete(ctx, owner, newest[2])); err != nil {
			t.Fatal(err)
		}
	})
	if !slices.Equal(got, newest) {
		t.Errorf("parts = %v, want %v once each", got, newest)
	}
	searched := e.walk(t, owner, ListFilter{Tab: TabMine, Query: "báo cáo"}, Part{Limit: 2}, func(part int) {
		if part == 1 {
			e.create(t, owner, "Báo cáo mới")
		}
	})
	if slices.Sort(searched); len(slices.Compact(searched)) < 7 {
		t.Errorf("search parts lost pages: %v", searched)
	}
}

func TestListPartRefusesABadCursor(t *testing.T) {
	e := newEnv(t)
	owner := e.user(t, "owner@x.com")
	for _, c := range []struct{ q, after string }{{"", "x"}, {"", "1.2"}, {"", "a.b.c"}, {"", "q.1.abc"}, {"x", "0.1.abc"}, {"x", "q.-1.abc"}} {
		if _, _, err := e.svc.ListPart(context.Background(), owner, ListFilter{Tab: TabMine, Query: c.q}, Part{Limit: 1, After: c.after}); !errors.Is(err, ErrInvalid) {
			t.Errorf("query %q after %q = %v", c.q, c.after, err)
		}
	}
	if _, _, err := e.svc.ListPart(context.Background(), owner, ListFilter{Tab: TabMine}, Part{Limit: -1}); !errors.Is(err, ErrInvalid) {
		t.Errorf("limit -1 = %v", err)
	}
}
