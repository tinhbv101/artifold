package digest

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

const (
	unsubscribePurpose = "digest-unsubscribe"
	unsubscribeTTL     = 60 * 24 * time.Hour
)

// ErrBadToken is any unsubscribe token that is malformed, forged, for another purpose or expired.
var ErrBadToken = errors.New("liên kết huỷ đăng ký không hợp lệ hoặc đã hết hạn")

// UnsubscribeToken signs the user id, purpose and expiry so the link works without a session.
func UnsubscribeToken(key []byte, uid int64, now time.Time) string {
	return signToken(key, unsubscribePurpose, uid, now.Add(unsubscribeTTL).Unix())
}

func signToken(key []byte, purpose string, uid, exp int64) string {
	id, e := strconv.FormatInt(uid, 10), strconv.FormatInt(exp, 10)
	return id + "." + e + "." + tokenMAC(key, purpose, id, e)
}

func tokenMAC(key []byte, purpose, id, exp string) string {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(purpose + "\x00" + id + "\x00" + exp))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// VerifyUnsubscribe returns the user id of a valid, unexpired unsubscribe token.
func VerifyUnsubscribe(key []byte, tok string, now time.Time) (int64, error) {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return 0, ErrBadToken
	}
	uid, err1 := strconv.ParseInt(parts[0], 10, 64)
	exp, err2 := strconv.ParseInt(parts[1], 10, 64)
	if err1 != nil || err2 != nil || uid <= 0 {
		return 0, ErrBadToken
	}
	if !hmac.Equal([]byte(parts[2]), []byte(tokenMAC(key, unsubscribePurpose, parts[0], parts[1]))) {
		return 0, ErrBadToken
	}
	if now.Unix() > exp {
		return 0, ErrBadToken
	}
	return uid, nil
}
