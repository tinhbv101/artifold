package push

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestStoreRegisterReownsAndUnregisterIsScoped(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(f.devices.Register(ctx, f.alice.ID, 0, "fcm", "tok1"))
	must(f.devices.Register(ctx, f.alice.ID, 0, "fcm", "tok1")) // repeat only bumps last_seen_at
	must(f.devices.Register(ctx, f.alice.ID, 0, "apns", "tok1"))
	if got, _ := f.devices.ForUser(ctx, f.alice.ID); len(got) != 2 {
		t.Fatalf("alice devices = %+v", got)
	}
	// Same phone, another account: the token moves to bob.
	must(f.devices.Register(ctx, f.bob.ID, 0, "fcm", "tok1"))
	if got, _ := f.devices.ForUser(ctx, f.alice.ID); len(got) != 1 || got[0].Platform != "apns" {
		t.Fatalf("alice after re-own = %+v", got)
	}
	// Alice cannot unregister bob's device.
	must(f.devices.Unregister(ctx, f.alice.ID, "fcm", "tok1"))
	got, _ := f.devices.ForUser(ctx, f.bob.ID)
	if len(got) != 1 || got[0].Token != "tok1" || got[0].UserID != f.bob.ID {
		t.Fatalf("bob devices = %+v", got)
	}
	must(f.devices.Unregister(ctx, f.bob.ID, "fcm", "tok1"))
	if got, _ := f.devices.ForUser(ctx, f.bob.ID); len(got) != 0 {
		t.Fatalf("bob after unregister = %+v", got)
	}
}

func TestStoreKeepsTenNewestDevices(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	f.devices.now = func() time.Time { return now }
	for i := range 12 {
		now = now.Add(time.Second)
		if err := f.devices.Register(ctx, f.alice.ID, 0, "fcm", fmt.Sprint("tok", i)); err != nil {
			t.Fatal(err)
		}
	}
	// Bob's device is not counted against alice.
	if err := f.devices.Register(ctx, f.bob.ID, 0, "fcm", "bob"); err != nil {
		t.Fatal(err)
	}
	got, err := f.devices.ForUser(ctx, f.alice.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 10 || got[0].Token != "tok2" || got[9].Token != "tok11" {
		t.Errorf("alice devices = %+v", got)
	}
}

func TestStorePurgeStale(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	now := time.Unix(1_800_000_000, 0)
	f.devices.now = func() time.Time { return now }
	if err := f.devices.Register(ctx, f.alice.ID, 0, "fcm", "old"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	if err := f.devices.Register(ctx, f.bob.ID, 0, "apns", "fresh"); err != nil {
		t.Fatal(err)
	}
	n, err := f.devices.PurgeStale(ctx, now.Add(-time.Minute))
	if err != nil || n != 1 {
		t.Fatalf("PurgeStale = %d, %v", n, err)
	}
	if got, _ := f.devices.ForUser(ctx, f.alice.ID); len(got) != 0 {
		t.Errorf("alice devices = %+v", got)
	}
	if got, _ := f.devices.ForUser(ctx, f.bob.ID); len(got) != 1 {
		t.Errorf("bob devices = %+v", got)
	}
}
