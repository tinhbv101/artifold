package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestMaintainUsesAdminTrashDays(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "owner@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	admin, err := a.store.UpsertUser(ctx, cfg.AdminEmail, "", "")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, u, "P", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := a.pages.Delete(ctx, u, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := a.pages.SetTrashDays(ctx, admin, 2); err != nil {
		t.Fatal(err)
	}
	maintain(ctx, a, time.Now().Add(3*24*time.Hour), cfg.TrashRetention)
	if err := a.pages.Restore(ctx, u, p.ID, ""); !errors.Is(err, pages.ErrNotFound) {
		t.Fatalf("restore after the admin's 2-day purge = %v", err)
	}
}
