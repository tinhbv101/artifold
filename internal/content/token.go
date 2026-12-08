package content

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Token grants read access to one page version until Exp. Public marks tokens issued through a public link.
type Token struct {
	PageID  string
	Version int
	Exp     time.Time
	Public  bool
}

var ErrBadToken = errors.New("content: invalid or expired token")

var b64 = base64.RawURLEncoding

// Sign returns "<payload>.<mac>", both base64url so the token is one path segment.
func Sign(key []byte, t Token) string {
	kind := "m"
	if t.Public {
		kind = "p"
	}
	payload := b64.EncodeToString(fmt.Appendf(nil, "%s|%d|%d|%s", t.PageID, t.Version, t.Exp.Unix(), kind))
	return payload + "." + b64.EncodeToString(mac(key, payload))
}

func Verify(key []byte, s string, now time.Time) (Token, error) {
	payload, sig, ok := strings.Cut(s, ".")
	if !ok {
		return Token{}, ErrBadToken
	}
	got, err := b64.DecodeString(sig)
	if err != nil || !hmac.Equal(got, mac(key, payload)) {
		return Token{}, ErrBadToken
	}
	raw, err := b64.DecodeString(payload)
	if err != nil {
		return Token{}, ErrBadToken
	}
	parts := strings.Split(string(raw), "|")
	if len(parts) != 4 || (parts[3] != "m" && parts[3] != "p") {
		return Token{}, ErrBadToken
	}
	v, err1 := strconv.Atoi(parts[1])
	exp, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil {
		return Token{}, ErrBadToken
	}
	t := Token{PageID: parts[0], Version: v, Exp: time.Unix(exp, 0), Public: parts[3] == "p"}
	if !now.Before(t.Exp) {
		return Token{}, ErrBadToken
	}
	return t, nil
}

func mac(key []byte, payload string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(payload))
	return m.Sum(nil)
}

// URL builds a content URL, percent-encoding each path segment.
func URL(contentOrigin, token, path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.TrimSuffix(contentOrigin, "/") + "/t/" + token + "/" + strings.Join(segs, "/")
}
