package notion

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealRoundTrip(t *testing.T) {
	s, err := NewSealer([]byte("signing-key"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := s.Seal(1, []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.Seal(1, []byte("secret"))
	if bytes.Contains(a, []byte("secret")) || bytes.Equal(a, b) {
		t.Fatal("sealed output must hide the plaintext and use a fresh nonce")
	}
	plain, err := s.Open(1, a)
	if err != nil || string(plain) != "secret" {
		t.Fatalf("Open = %q, %v", plain, err)
	}
	if _, err := s.Open(1, a[:5]); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("short input err = %v", err)
	}
}

func TestOpenWithOtherKeyIsUnreadable(t *testing.T) {
	s1, _ := NewSealer([]byte("key one"))
	s2, _ := NewSealer([]byte("key two"))
	sealed, _ := s1.Seal(1, []byte("secret"))
	if _, err := s2.Open(1, sealed); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("err = %v, want ErrUnreadable", err)
	}
}

func TestOpenForOtherUserIsUnreadable(t *testing.T) {
	s, _ := NewSealer([]byte("signing-key"))
	sealed, _ := s.Seal(1, []byte("secret"))
	if _, err := s.Open(2, sealed); !errors.Is(err, ErrUnreadable) {
		t.Fatalf("err = %v, want ErrUnreadable", err)
	}
}

func TestNewSealerRejectsEmptyKey(t *testing.T) {
	if _, err := NewSealer(nil); err == nil {
		t.Fatal("want error")
	}
}
