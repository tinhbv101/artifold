package notion

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
)

var ErrUnreadable = errors.New("notion token is unreadable")

// Sealer encrypts Notion tokens at rest with AES-256-GCM.
type Sealer struct{ aead cipher.AEAD }

func NewSealer(signingKey []byte) (*Sealer, error) {
	if len(signingKey) == 0 {
		return nil, errors.New("notion: empty signing key")
	}
	key, err := hkdf.Key(sha256.New, signingKey, nil, "artifold notion token v1", 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Sealer{aead: aead}, nil
}

// Seal returns nonce || ciphertext, bound to user so a row copied to another user does not open.
func (s *Sealer) Seal(user int64, plain []byte) ([]byte, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return s.aead.Seal(nonce, nonce, plain, userAD(user)), nil
}

func (s *Sealer) Open(user int64, sealed []byte) ([]byte, error) {
	n := s.aead.NonceSize()
	if len(sealed) < n {
		return nil, ErrUnreadable
	}
	plain, err := s.aead.Open(nil, sealed[:n], sealed[n:], userAD(user))
	if err != nil {
		return nil, ErrUnreadable
	}
	return plain, nil
}

func userAD(user int64) []byte { return binary.BigEndian.AppendUint64(nil, uint64(user)) }
