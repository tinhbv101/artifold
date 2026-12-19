package digest

import (
	"errors"
	"strings"
	"testing"
	"time"
)

var testKey = []byte("0123456789abcdef0123456789abcdef")

func TestUnsubscribeTokenRoundTrip(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tok := UnsubscribeToken(testKey, 42, now)
	uid, err := VerifyUnsubscribe(testKey, tok, now.Add(time.Hour))
	if err != nil || uid != 42 {
		t.Fatalf("verify = %d, %v", uid, err)
	}
}

func TestUnsubscribeTokenRejects(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	tok := UnsubscribeToken(testKey, 42, now)
	parts := strings.Split(tok, ".")
	other := signToken(testKey, "csrf", 42, now.Add(unsubscribeTTL).Unix())
	cases := map[string]struct {
		tok string
		at  time.Time
	}{
		"expired":       {tok, now.Add(unsubscribeTTL + time.Second)},
		"swapped user":  {"43." + parts[1] + "." + parts[2], now},
		"later expiry":  {parts[0] + ".9999999999." + parts[2], now},
		"tampered mac":  {parts[0] + "." + parts[1] + "." + strings.Repeat("A", len(parts[2])), now},
		"other purpose": {other, now},
		"other key":     {UnsubscribeToken([]byte("ffffffffffffffffffffffffffffffff"), 42, now), now},
		"garbage":       {"x.y", now},
		"empty":         {"", now},
	}
	for name, c := range cases {
		if _, err := VerifyUnsubscribe(testKey, c.tok, c.at); !errors.Is(err, ErrBadToken) {
			t.Errorf("%s: err = %v, want ErrBadToken", name, err)
		}
	}
}
