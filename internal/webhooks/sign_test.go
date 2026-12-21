package webhooks

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func TestSignCoversTimestampAndBody(t *testing.T) {
	secret := []byte("whsec_test")
	body := []byte(`{"type":"page.created"}`)
	got := Sign(secret, 1766300000, body)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("1766300000." + string(body)))
	if want := "sha256=" + hex.EncodeToString(mac.Sum(nil)); got != want {
		t.Fatalf("Sign = %s, want %s", got, want)
	}
	if Sign(secret, 1766300001, body) == got {
		t.Error("timestamp not signed")
	}
	if Sign(secret, 1766300000, []byte(`{"type":"page.versioned"}`)) == got {
		t.Error("body not signed")
	}
}

func TestVerify(t *testing.T) {
	secret := []byte("whsec_test")
	body := []byte(`{}`)
	now := time.Unix(1766300000, 0)
	sig := Sign(secret, now.Unix(), body)
	if err := Verify(secret, sig, "1766300000", body, now.Add(time.Minute)); err != nil {
		t.Fatalf("valid: %v", err)
	}
	if Verify(secret, sig, "1766300000", body, now.Add(ReplayWindow+time.Second)) == nil {
		t.Error("old timestamp accepted")
	}
	if Verify(secret, sig, "1766300001", body, now) == nil {
		t.Error("changed timestamp accepted")
	}
	if Verify([]byte("other"), sig, "1766300000", body, now) == nil {
		t.Error("wrong secret accepted")
	}
	if Verify(secret, strings.TrimPrefix(sig, "sha256="), "1766300000", body, now) == nil {
		t.Error("missing scheme accepted")
	}
}

func TestTokensAreRandomAndHashedOneWay(t *testing.T) {
	a, b := NewToken(), NewToken()
	if a == b || len(a) < 40 {
		t.Fatalf("tokens %q %q", a, b)
	}
	if HashToken(a) == a || HashToken(a) != HashToken(a) || HashToken(a) == HashToken(b) {
		t.Error("hash not stable or not one-way")
	}
	if !validToken(a) || validToken("../x") || validToken("") {
		t.Error("validToken")
	}
}
