package content

import (
	"fmt"
	"strconv"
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

func TestSignVerifyCarriesUser(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	got, err := Verify(key, Sign(key, Token{PageID: "p", Version: 2, Exp: now.Add(time.Minute), UserID: 42}), now)
	if err != nil || got.UserID != 42 || got.Public {
		t.Fatalf("got %+v err %v", got, err)
	}
}

// signRaw signs a hand-built payload, as an older or foreign signer would.
func signRaw(key []byte, raw string) string {
	payload := b64.EncodeToString([]byte(raw))
	return payload + "." + b64.EncodeToString(mac(key, payload))
}

func TestVerifyAcceptsOldPayload(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	s := signRaw(key, fmt.Sprintf("p|3|%d|m", now.Add(time.Minute).Unix()))
	got, err := Verify(key, s, now)
	if err != nil || got.PageID != "p" || got.Version != 3 || got.UserID != 0 {
		t.Fatalf("got %+v err %v", got, err)
	}
}

func TestVerifyRejectsBadUser(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	exp := now.Add(time.Minute).Unix()
	for _, raw := range []string{
		fmt.Sprintf("p|1|%d|m|x", exp),
		fmt.Sprintf("p|1|%d|m|-1", exp),
		fmt.Sprintf("p|1|%d|p|7", exp), // public tokens carry no user
		fmt.Sprintf("p|1|%d|m|1|extra", exp),
	} {
		if _, err := Verify(key, signRaw(key, raw), now); err != ErrBadToken {
			t.Fatalf("%q: err = %v, want ErrBadToken", raw, err)
		}
	}
}

func TestLiveTokenRoundTrip(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	lt := LiveToken{PageID: "7f0c3c1e-2b1a-4d5e-9f00-112233445566", UserID: 42, Exp: now.Add(12 * time.Hour)}
	s := SignLive(key, lt)
	if strings.Contains(s, "/") {
		t.Fatalf("token contains '/': %q", s)
	}
	got, err := VerifyLive(key, s, now)
	if err != nil || got.PageID != lt.PageID || got.UserID != 42 || !got.Exp.Equal(lt.Exp) {
		t.Fatalf("got %+v err %v", got, err)
	}
	if _, err := VerifyLive([]byte("other-key"), s, now); err != ErrBadToken {
		t.Fatalf("other key: err = %v", err)
	}
}

func TestLiveTokenIsNotContentToken(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	exp := now.Add(time.Hour)
	live := SignLive(key, LiveToken{PageID: "p", UserID: 1, Exp: exp})
	if _, err := Verify(key, live, now); err != ErrBadToken {
		t.Fatalf("live as content: err = %v", err)
	}
	for _, tok := range []Token{
		{PageID: "p", Version: 1, Exp: exp, UserID: 1},
		{PageID: "live", Version: 1, Exp: exp, UserID: 1},
		{PageID: "p", Version: 1, Exp: exp, Public: true},
	} {
		if _, err := VerifyLive(key, Sign(key, tok), now); err != ErrBadToken {
			t.Fatalf("content %+v as live: err = %v", tok, err)
		}
	}
	// An old 4-part content token whose page id is "live" still does not parse as live.
	old := signRaw(key, fmt.Sprintf("live|1|%d|m", exp.Unix()))
	if _, err := VerifyLive(key, old, now); err != ErrBadToken {
		t.Fatalf("old content as live: err = %v", err)
	}
}

func TestLiveTokenExpires(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	s := SignLive(key, LiveToken{PageID: "p", UserID: 1, Exp: now.Add(time.Minute)})
	for _, at := range []time.Time{now.Add(time.Minute), now.Add(time.Hour)} {
		if _, err := VerifyLive(key, s, at); err != ErrBadToken {
			t.Fatalf("at %v: err = %v", at, err)
		}
	}
}

func TestRenderTokenRoundTrip(t *testing.T) {
	key := []byte("k")
	now := time.Unix(1_800_000_000, 0)
	s := Sign(key, Token{PageID: "p", Version: 2, Exp: now.Add(time.Minute), Render: true, RenderFor: 7, UserID: 9})
	got, err := Verify(key, s, now)
	if err != nil || !got.Render || got.RenderFor != 7 || got.UserID != 0 || got.Public || got.PageID != "p" || got.Version != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	for name, raw := range map[string]string{
		"no owner":  "p|2|1800000060|r|0",
		"4-part":    "p|2|1800000060|r",
		"bad owner": "p|2|1800000060|r|x",
		"neg owner": "p|2|1800000060|r|-3",
	} {
		if _, err := Verify(key, signPayload(key, raw), now); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSnapshotToken(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	s := Sign(key, Token{PageID: "p1", Version: 2, Exp: now.Add(time.Minute), UserID: 7, Snapshot: 42})
	got, err := Verify(key, s, now)
	if err != nil || got.UserID != 7 || got.Snapshot != 42 || got.Public || got.Render {
		t.Fatalf("got %+v, %v", got, err)
	}
	for name, payload := range map[string]string{
		"no user":       "p1|2|1800000060|s|0|42",
		"no snapshot":   "p1|2|1800000060|s|7|0",
		"snapshot on m": "p1|2|1800000060|m|7|42",
		"short":         "p1|2|1800000060|s|7",
	} {
		if _, err := Verify(key, signPayload(key, payload), now); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
}

func TestShellClaimRoundTrip(t *testing.T) {
	now := time.Now()
	exp := time.Unix(now.Add(time.Minute).Unix(), 0)
	key := []byte("k")
	for name, tok := range map[string]Token{
		"member": {PageID: "p", Version: 2, Exp: exp, UserID: 7}, "view": {PageID: "p", Version: 2, Exp: exp, UserID: 7, View: true},
		"public": {PageID: "p", Version: 2, Exp: exp, Public: true}, "public gen": {PageID: "p", Version: 2, Exp: exp, Public: true, LinkGen: -9},
		"render": {PageID: "p", Version: 2, Exp: exp, Render: true, RenderFor: 7},
	} {
		for _, shell := range []bool{false, true} {
			tok.Shell = shell
			got, err := Verify(key, Sign(key, tok), now)
			if err != nil || got != tok {
				t.Errorf("%s shell=%v: %+v %v", name, shell, got, err)
			}
			if _, err := VerifyLive(key, Sign(key, tok), now); err == nil {
				t.Errorf("%s parses as a live token", name)
			}
		}
	}
	for _, shell := range []bool{false, true} {
		lt := LiveToken{PageID: "p", UserID: 7, Exp: exp, Shell: shell}
		got, err := VerifyLive(key, SignLive(key, lt), now)
		if err != nil || got != lt {
			t.Errorf("live shell=%v: %+v %v", shell, got, err)
		}
		if _, err := Verify(key, SignLive(key, lt), now); err == nil {
			t.Error("live token parses as a content token")
		}
	}
	old, err := Verify(key, signPayload(key, "p|1|"+strconv.FormatInt(exp.Unix(), 10)+"|m"), now)
	if err != nil || old.Shell {
		t.Errorf("four-part token: %+v %v", old, err)
	}
}

func TestTokensCarryTheSession(t *testing.T) {
	key := []byte("test-key-0123456789")
	now := time.Unix(1_800_000_000, 0)
	exp := now.Add(time.Minute)
	for _, tok := range []Token{
		{PageID: "p", Version: 1, Exp: exp, UserID: 7, Session: 12},
		{PageID: "p", Version: 1, Exp: exp, UserID: 7, Session: 12, Shell: true},
		{PageID: "p", Version: 1, Exp: exp, UserID: 7, Session: 12, View: true},
		{PageID: "p", Version: 1, Exp: exp, UserID: 7, Session: 12, Snapshot: 3},
		{PageID: "p", Version: 1, Exp: exp, UserID: 7},
	} {
		if got, err := Verify(key, Sign(key, tok), now); err != nil || got != tok {
			t.Errorf("got %+v %v, want %+v", got, err, tok)
		}
	}
	for _, tok := range []LiveToken{{PageID: "p", UserID: 7, Session: 12, Exp: exp, Shell: true}, {PageID: "p", UserID: 7, Exp: exp}} {
		if got, err := VerifyLive(key, SignLive(key, tok), now); err != nil || got != tok {
			t.Errorf("got %+v %v, want %+v", got, err, tok)
		}
	}
	at := strconv.FormatInt(exp.Unix(), 10)
	for _, raw := range []string{"p|1|" + at + "|m|7.0", "p|1|" + at + "|m|7.-1", "p|1|" + at + "|m|7.x", "p|1|" + at + "|m|7.", "p|1|" + at + "|p|0.4", "p|1|" + at + "|r|7.4", "p|1|" + at + "|s|7.0|3"} {
		if got, err := Verify(key, signPayload(key, raw), now); err == nil {
			t.Errorf("%s = %+v", raw, got)
		}
	}
	if got, err := VerifyLive(key, signPayload(key, "live|p|7.0|"+at), now); err == nil {
		t.Errorf("live = %+v", got)
	}
}
