package webhooks

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	SignatureHeader = "X-Artifold-Signature"
	TimestampHeader = "X-Artifold-Timestamp"
	EventHeader     = "X-Artifold-Event"
	// ReplayWindow is how old a timestamp a receiver should still accept.
	ReplayWindow = 5 * time.Minute
)

var tokenRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// NewToken returns 32 random bytes as hex, for secret URLs and signing secrets.
func NewToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

// HashToken is what is stored for a secret URL token.
func HashToken(tok string) string {
	h := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(h[:])
}

func validToken(tok string) bool { return tokenRe.MatchString(tok) }

// Sign returns the X-Artifold-Signature value: HMAC-SHA256 over "<unix timestamp>.<body>".
func Sign(secret []byte, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(strconv.FormatInt(ts, 10) + "."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// Verify checks a delivery as a receiver would: the signature over timestamp and body, and a timestamp within ReplayWindow of now.
func Verify(secret []byte, signature, timestamp string, body []byte, now time.Time) error {
	ts, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("bad timestamp")
	}
	if d := now.Sub(time.Unix(ts, 0)); d > ReplayWindow || d < -ReplayWindow {
		return errors.New("timestamp outside the replay window")
	}
	if !strings.HasPrefix(signature, "sha256=") || !hmac.Equal([]byte(signature), []byte(Sign(secret, ts, body))) {
		return errors.New("bad signature")
	}
	return nil
}
