package content

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestSignVerify(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	tok := Token{PageID: "7f0c3c1e-2b1a-4d5e-9f00-112233445566", Version: 3, Exp: now.Add(15 * time.Minute)}
	s := Sign(key, tok)
	if strings.Contains(s, "/") {
		t.Fatalf("token contains '/': %q", s)
	}
	got, err := Verify(key, s, now)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	if got.PageID != tok.PageID || got.Version != tok.Version || !got.Exp.Equal(tok.Exp) {
		t.Fatalf("got %+v, want %+v", got, tok)
	}

	payload, sig, _ := strings.Cut(s, ".")
	flip := func(s string) string {
		b := []byte(s)
		if b[0] == 'A' {
			b[0] = 'B'
		} else {
			b[0] = 'A'
		}
		return string(b)
	}
	other := Sign(key, Token{PageID: tok.PageID, Version: 4, Exp: tok.Exp})
	otherPayload, _, _ := strings.Cut(other, ".")

	cases := []struct {
		name string
		key  []byte
		s    string
		now  time.Time
	}{
		{"tampered signature", key, payload + "." + flip(sig), now},
		{"tampered version", key, otherPayload + "." + sig, now},
		{"expired", key, s, tok.Exp.Add(time.Second)},
		{"different key", []byte("other-key"), s, now},
		{"garbage", key, "not-a-token", now},
		{"empty", key, "", now},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := Verify(c.key, c.s, c.now); err == nil {
				t.Fatal("want error")
			}
		})
	}
}

func TestURL(t *testing.T) {
	got := URL("https://c.example", "TOK", "css/main style.css")
	if want := "https://c.example/t/TOK/css/main%20style.css"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := URL("https://c.example", "TOK", ""); got != "https://c.example/t/TOK/" {
		t.Fatalf("empty path: got %q", got)
	}
}

func TestTokenKindRoundTrip(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	for _, public := range []bool{false, true} {
		s := Sign(key, Token{PageID: "p", Version: 1, Exp: now.Add(time.Minute), Public: public})
		got, err := Verify(key, s, now)
		if err != nil || got.Public != public {
			t.Fatalf("public=%v: got %+v err %v", public, got, err)
		}
	}
}

func TestVerifyRejectsThreeFieldToken(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	exp := now.Add(time.Minute).Unix()
	// An unknown kind is refused too.
	for _, raw := range []string{fmt.Sprintf("p|1|%d", exp), fmt.Sprintf("p|1|%d|x", exp)} {
		payload := b64.EncodeToString([]byte(raw))
		s := payload + "." + b64.EncodeToString(mac(key, payload))
		if _, err := Verify(key, s, now); err != ErrBadToken {
			t.Fatalf("%q: err = %v, want ErrBadToken", raw, err)
		}
	}
}
