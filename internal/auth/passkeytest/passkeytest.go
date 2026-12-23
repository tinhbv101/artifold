// Package passkeytest is a software passkey for tests: it answers real WebAuthn options with real signatures.
package passkeytest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"net/url"
	"testing"

	"github.com/go-webauthn/webauthn/protocol/webauthncbor"
)

const (
	flagPresent    = 0x01
	flagVerified   = 0x04
	flagEligible   = 0x08
	flagBackedUp   = 0x10
	flagAttested   = 0x40
	flagExtensions = 0x80
	coseES256      = -7
	credentialSize = 32
)

// Key is one passkey on one device. Origin is where the browser says it is; the RP id comes from the options.
type Key struct {
	T              testing.TB
	Origin         string
	ID, UserHandle []byte
	Count          uint32
	// Counting makes the counter grow with each use, as hardware keys do; synced passkeys keep it at 0.
	Counting bool
	// Synced sets the backup flags, as passkeys kept by a phone or password manager do.
	Synced bool
	// Unverified leaves out user verification.
	Unverified bool
	// Extended makes the device add extension outputs nobody asked for, as security keys do with credProtect.
	Extended bool
	private  *ecdsa.PrivateKey
}

// New returns an unregistered passkey used from origin.
func New(t testing.TB, origin string) *Key {
	t.Helper()
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := make([]byte, credentialSize)
	if _, err := rand.Read(id); err != nil {
		t.Fatal(err)
	}
	return &Key{T: t, Origin: origin, ID: id, private: private}
}

// Options is the part of the server's options a client reads.
type Options struct {
	PublicKey struct {
		Challenge string `json:"challenge"`
		RPID      string `json:"rpId"`
		RP        struct {
			ID string `json:"id"`
		} `json:"rp"`
		User struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"user"`
		Attestation      string `json:"attestation"`
		UserVerification string `json:"userVerification"`
		Selection        struct {
			ResidentKey      string `json:"residentKey"`
			UserVerification string `json:"userVerification"`
		} `json:"authenticatorSelection"`
		Exclude []struct {
			ID string `json:"id"`
		} `json:"excludeCredentials"`
		Allow []struct {
			ID string `json:"id"`
		} `json:"allowCredentials"`
	} `json:"publicKey"`
}

// Parse decodes the server's options.
func Parse(t testing.TB, options []byte) Options {
	t.Helper()
	var o Options
	if err := json.Unmarshal(options, &o); err != nil {
		t.Fatalf("options %s: %v", options, err)
	}
	return o
}

func b64(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func (k *Key) encode(v any) []byte {
	k.T.Helper()
	b, err := webauthncbor.Marshal(v)
	if err != nil {
		k.T.Fatal(err)
	}
	return b
}

func (k *Key) response(fields map[string]any) string {
	k.T.Helper()
	b, err := json.Marshal(map[string]any{"id": b64(k.ID), "rawId": b64(k.ID), "type": "public-key", "response": fields})
	if err != nil {
		k.T.Fatal(err)
	}
	return string(b)
}

func (k *Key) clientData(kind, challenge string) []byte {
	k.T.Helper()
	b, err := json.Marshal(map[string]any{"type": kind, "challenge": challenge, "origin": k.Origin, "crossOrigin": false})
	if err != nil {
		k.T.Fatal(err)
	}
	return b
}

func (k *Key) authData(rpID string, extra byte) []byte {
	flags := flagPresent | extra
	if !k.Unverified {
		flags |= flagVerified
	}
	if k.Synced {
		flags |= flagEligible | flagBackedUp
	}
	if k.Extended {
		flags |= flagExtensions
	}
	if k.Counting {
		k.Count++
	}
	hash := sha256.Sum256([]byte(rpID))
	return binary.BigEndian.AppendUint32(append(hash[:], flags), k.Count)
}

// Create answers registration options with a new credential and no attestation.
func (k *Key) Create(options []byte) string {
	k.T.Helper()
	o := Parse(k.T, options)
	handle, err := base64.RawURLEncoding.DecodeString(o.PublicKey.User.ID)
	if err != nil {
		k.T.Fatal(err)
	}
	k.UserHandle = handle
	point, err := k.private.PublicKey.Bytes()
	if err != nil {
		k.T.Fatal(err)
	}
	data := append(k.authData(o.PublicKey.RP.ID, flagAttested), make([]byte, 16)...)
	data = append(binary.BigEndian.AppendUint16(data, uint16(len(k.ID))), k.ID...)
	data = append(data, k.encode(map[int]any{1: 2, 3: coseES256, -1: 1, -2: point[1:33], -3: point[33:]})...)
	if k.Extended {
		data = append(data, k.encode(map[string]any{"credProtect": 2})...)
	}
	return k.response(map[string]any{
		"clientDataJSON":    b64(k.clientData("webauthn.create", o.PublicKey.Challenge)),
		"attestationObject": b64(k.encode(map[string]any{"fmt": "none", "attStmt": map[string]any{}, "authData": data})),
		"transports":        []string{"internal"},
	})
}

// Get answers sign-in options with a signed assertion.
func (k *Key) Get(options []byte) string {
	k.T.Helper()
	o := Parse(k.T, options)
	data, client := k.authData(o.PublicKey.RPID, 0), k.clientData("webauthn.get", o.PublicKey.Challenge)
	if k.Extended {
		data = append(data, k.encode(map[string]any{"credProtect": 2})...)
	}
	hash := sha256.Sum256(client)
	digest := sha256.Sum256(append(append([]byte{}, data...), hash[:]...))
	sig, err := ecdsa.SignASN1(rand.Reader, k.private, digest[:])
	if err != nil {
		k.T.Fatal(err)
	}
	return k.response(map[string]any{
		"clientDataJSON": b64(client), "authenticatorData": b64(data), "signature": b64(sig), "userHandle": b64(k.UserHandle),
	})
}

// Form is the body a browser posts with a credential.
func Form(credential string, more ...string) url.Values {
	v := url.Values{"credential": {credential}}
	for i := 0; i+1 < len(more); i += 2 {
		v.Set(more[i], more[i+1])
	}
	return v
}
