package push

import (
	"context"
	"testing"
)

func TestAPushTokenBelongsToTheSessionThatRegisteredIt(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	session := func(user int64, hash string) int64 {
		t.Helper()
		var id int64
		if err := f.devices.db.QueryRow(`INSERT INTO sessions(token_hash, user_id, expires_at, created_at) VALUES (?, ?, 9999999999, 1) RETURNING id`, hash, user).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	end := func(id int64) {
		t.Helper()
		if _, err := f.devices.db.Exec(`DELETE FROM sessions WHERE id = ?`, id); err != nil {
			t.Fatal(err)
		}
	}
	left := func(want int) {
		t.Helper()
		if got, err := f.devices.ForUser(ctx, f.alice.ID); err != nil || len(got) != want {
			t.Errorf("devices = %+v %v, want %d", got, err, want)
		}
	}
	first, second := session(f.alice.ID, "one"), session(f.alice.ID, "two")
	for _, at := range []int64{0, first, second} {
		if err := f.devices.Register(ctx, f.alice.ID, at, "fcm", "phone"); err != nil {
			t.Fatal(err)
		}
	}
	end(first)
	left(1)
	end(second)
	left(0)
	if err := f.devices.Register(ctx, f.alice.ID, second, "fcm", "phone"); err == nil {
		t.Error("a session that has ended registered a token")
	}
	left(0)
}
