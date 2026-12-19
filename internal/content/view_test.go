package content

import (
	"testing"
	"time"
)

func TestViewTokenRoundTrip(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	s := Sign(key, Token{PageID: "p", Version: 1, Exp: now.Add(time.Minute), UserID: 7, View: true})
	got, err := Verify(key, s, now)
	if err != nil || !got.View || got.UserID != 7 || got.Public || got.Render {
		t.Fatalf("got %+v err %v", got, err)
	}
	if got, _ := Verify(key, Sign(key, Token{PageID: "p", Version: 1, Exp: now.Add(time.Minute), UserID: 7}), now); got.View {
		t.Fatal("member token reads as view-only")
	}
	if _, err := Verify(key, Sign(key, Token{PageID: "p", Version: 1, Exp: now.Add(time.Minute), View: true}), now); err == nil {
		t.Fatal("view token without a user verified")
	}
}
