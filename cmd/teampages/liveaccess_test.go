package main

import (
	"context"
	"strings"
	"testing"
)

func TestLiveNameNeverFallsBackToEmail(t *testing.T) {
	a, _ := newTestApp(t)
	ctx := context.Background()
	u, err := a.store.UpsertUser(ctx, "nameless@example.com", "", "")
	if err != nil {
		t.Fatal(err)
	}
	name, err := liveAccess{a.pages, a.store}.UserName(ctx, u.ID)
	if err != nil || name == "" || strings.Contains(name, "nameless") {
		t.Fatalf("UserName = %q %v", name, err)
	}
}
