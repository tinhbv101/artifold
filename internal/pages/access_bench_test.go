package pages

import (
	"context"
	"fmt"
	"testing"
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
