package pages

import (
	"context"
	"fmt"
	"testing"

	"teampages/internal/auth"
)

func BenchmarkAuthorizeOnePage(b *testing.B) {
	e := newEnv(b)
	ctx := context.Background()
	owner := e.user(b, "owner@x.com")
	viewer := e.user(b, "viewer@x.com")
	var last Page
	for i := range 2000 {
		last = e.create(b, owner, fmt.Sprint("Trang ", i))
		if err := e.svc.SetTeamAccess(ctx, owner, last.ID, RoleView); err != nil {
			b.Fatal(err)
		}
	}
	b.ResetTimer()
	for b.Loop() {
		if _, err := e.svc.authorize(ctx, viewer, last.ID, RoleView); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkAuthorizeInheritedPage(b *testing.B) {
	e, viewer, leaf := inheritedChains(b, 100, maxTreeDepth)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		if _, err := e.svc.authorize(ctx, viewer, leaf.ID, RoleView); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkListInheritedPages(b *testing.B) {
	for _, depth := range []int{1, 4, maxTreeDepth} {
		b.Run(fmt.Sprint("depth", depth), func(b *testing.B) { benchList(b, depth) })
	}
}

func benchList(b *testing.B, depth int) {
	e, viewer, _ := inheritedChains(b, 2000/depth, depth)
	ctx := context.Background()
	b.ResetTimer()
	for b.Loop() {
		ps, err := e.svc.List(ctx, viewer, ListFilter{Tab: TabAll})
		if err != nil || len(ps) != 2000 {
			b.Fatal(len(ps), err)
		}
	}
}

func inheritedChains(b *testing.B, chains, depth int) (*env, auth.User, Page) {
	e := newEnv(b)
	ctx := context.Background()
	owner := e.user(b, "owner@x.com")
	viewer := e.user(b, "viewer@x.com")
	var leaf Page
	for range chains {
		top := e.create(b, owner, "Gốc")
		if err := e.svc.SetShare(ctx, owner, top.ID, viewer.Email, RoleView); err != nil {
			b.Fatal(err)
		}
		leaf = top
		for i := range depth - 1 {
			next := e.create(b, owner, fmt.Sprint("Trang ", i))
			if _, err := e.svc.db.Exec(`UPDATE pages SET parent_id = ?, inherit_access = 1 WHERE id = ?`, leaf.ID, next.ID); err != nil {
				b.Fatal(err)
			}
			leaf = next
		}
	}
	return e, viewer, leaf
}

func BenchmarkSetParentInherited(b *testing.B) {
	e, _, leaf := inheritedChains(b, 100, maxTreeDepth)
	ctx := context.Background()
	owner, err := e.users.UserByEmail(ctx, "owner@x.com")
	if err != nil {
		b.Fatal(err)
	}
	other := e.create(b, owner, "Khác")
	targets := []string{other.ID, ""}
	b.ResetTimer()
	i := 0
	for b.Loop() {
		if err := confirmed(func(c string) error { return e.svc.SetParent(ctx, owner, leaf.ID, targets[i%2], -1, c) }); err != nil {
			b.Fatal(err)
		}
		i++
	}
}
