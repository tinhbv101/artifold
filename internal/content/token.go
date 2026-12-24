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
// UserID is the member viewer, 0 for public tokens and for old 4-part payloads.
// Render tokens let the thumbnail renderer read a live page as RenderFor while carrying no user.
// LinkGen is the public link generation a public token was issued under; 0 for every other token.
// View marks a member token for an embedded page: the live stream gives it no edit rights and no live token.
// Session is the sign-in session the token was given to, 0 when there is none or the token is older than sessions in tokens.
// Shell says the version holds nothing but the app's own runtime (pages.ShellVersion), so no page author's script holds the token.
type Token struct {
	PageID    string
	Version   int
	Exp       time.Time
	Public    bool
	UserID    int64
	Render    bool
	RenderFor int64
	Snapshot  int64
	LinkGen   int64
	View      bool
	Session   int64
	Shell     bool
}

// LiveToken lets one user write to a page's live data until Exp, outliving the content token; Shell and Session are copied
// from the token it came from, and the token ends with that session.
type LiveToken struct {
	PageID  string
	UserID  int64
	Session int64
	Exp     time.Time
	Shell   bool
}

var ErrBadToken = errors.New("content: invalid or expired token")

var b64 = base64.RawURLEncoding

const shellMark = "+"

// Sign returns "<payload>.<mac>", both base64url so the token is one path segment.
func Sign(key []byte, t Token) string {
	kind, uid, shell := "m", signedUser(t.UserID, t.Session), ""
	if t.Shell {
		shell = shellMark
	}
	if t.Snapshot > 0 {
		return signPayload(key, fmt.Sprintf("%s|%d|%d|s|%s|%d", t.PageID, t.Version, t.Exp.Unix(), uid, t.Snapshot))
	}
	if t.Render {
		kind, uid = "r", signedUser(t.RenderFor, 0)
	} else if t.View {
		kind = "v"
	} else if t.Public {
		kind = "p"
		if t.LinkGen != 0 {
			return signPayload(key, fmt.Sprintf("%s|%d|%d|p%s|%s|%d", t.PageID, t.Version, t.Exp.Unix(), shell, uid, t.LinkGen))
		}
	}
	return signPayload(key, fmt.Sprintf("%s|%d|%d|%s%s|%s", t.PageID, t.Version, t.Exp.Unix(), kind, shell, uid))
}

// signedUser writes "user" or "user.session"; the first is also how tokens looked before they carried a session.
func signedUser(uid, session int64) string {
	if session == 0 {
		return strconv.FormatInt(uid, 10)
	}
	return fmt.Sprintf("%d.%d", uid, session)
}

func parseSignedUser(s string) (uid, session int64, err error) {
	user, rest, has := strings.Cut(s, ".")
	if uid, err = strconv.ParseInt(user, 10, 64); err != nil || !has {
		return uid, 0, err
	}
	if session, err = strconv.ParseInt(rest, 10, 64); err == nil && (session <= 0 || uid <= 0) {
		err = ErrBadToken
	}
	return uid, session, err
}

func Verify(key []byte, s string, now time.Time) (Token, error) {
	parts, ok := verifyParts(key, s)
	if ok && len(parts) == 6 && parts[3] == "s" {
		return verifySnapshot(parts, now)
	}
	var shell bool
	if ok && len(parts) > 4 {
		parts[3], shell = strings.CutSuffix(parts[3], shellMark)
	}
	var gen int64
	if ok && len(parts) == 6 && parts[3] == "p" {
		g, err := strconv.ParseInt(parts[5], 10, 64)
		if err != nil || g == 0 {
			return Token{}, ErrBadToken
		}
		gen, parts = g, parts[:5]
	}
	// 4 parts: payloads signed before tokens carried the user; they expire within the content TTL.
	if !ok || (len(parts) != 4 && len(parts) != 5) || (parts[3] != "m" && parts[3] != "p" && parts[3] != "r" && parts[3] != "v") {
		return Token{}, ErrBadToken
	}
	v, err1 := strconv.Atoi(parts[1])
	exp, err2 := strconv.ParseInt(parts[2], 10, 64)
	if err1 != nil || err2 != nil {
		return Token{}, ErrBadToken
	}
	t := Token{PageID: parts[0], Version: v, Exp: time.Unix(exp, 0), Public: parts[3] == "p", Render: parts[3] == "r", View: parts[3] == "v", LinkGen: gen, Shell: shell}
	if len(parts) == 5 {
		uid, session, err := parseSignedUser(parts[4])
		if err != nil || uid < 0 || (t.Public && uid != 0) || (t.Render && session != 0) || ((t.Render || t.View) && uid == 0) {
			return Token{}, ErrBadToken
		}
		// The owner goes in RenderFor, never UserID, so no user check ever accepts a render token.
		if t.Render {
			t.RenderFor = uid
		} else {
			t.UserID, t.Session = uid, session
		}
	} else if t.Render || t.View {
		return Token{}, ErrBadToken
	}
	if !now.Before(t.Exp) {
		return Token{}, ErrBadToken
	}
	return t, nil
}

func verifySnapshot(parts []string, now time.Time) (Token, error) {
	v, err1 := strconv.Atoi(parts[1])
	exp, err2 := strconv.ParseInt(parts[2], 10, 64)
	uid, session, err3 := parseSignedUser(parts[4])
	snap, err4 := strconv.ParseInt(parts[5], 10, 64)
	if errors.Join(err1, err2, err3, err4) != nil || uid <= 0 || snap <= 0 || !now.Before(time.Unix(exp, 0)) {
		return Token{}, ErrBadToken
	}
	return Token{PageID: parts[0], Version: v, Exp: time.Unix(exp, 0), UserID: uid, Session: session, Snapshot: snap}, nil
}

// SignLive signs "live|page|user|exp"; the leading tag and field order keep it from parsing as a content token.
func SignLive(key []byte, t LiveToken) string {
	tag := "live"
	if t.Shell {
		tag += shellMark
	}
	return signPayload(key, fmt.Sprintf("%s|%s|%s|%d", tag, t.PageID, signedUser(t.UserID, t.Session), t.Exp.Unix()))
}

func VerifyLive(key []byte, s string, now time.Time) (LiveToken, error) {
	parts, ok := verifyParts(key, s)
	if !ok || len(parts) != 4 {
		return LiveToken{}, ErrBadToken
	}
	tag, shell := strings.CutSuffix(parts[0], shellMark)
	if tag != "live" {
		return LiveToken{}, ErrBadToken
	}
	uid, session, err1 := parseSignedUser(parts[2])
	exp, err2 := strconv.ParseInt(parts[3], 10, 64)
	if err1 != nil || err2 != nil || uid <= 0 {
		return LiveToken{}, ErrBadToken
	}
	t := LiveToken{PageID: parts[1], UserID: uid, Session: session, Exp: time.Unix(exp, 0), Shell: shell}
	if !now.Before(t.Exp) {
		return LiveToken{}, ErrBadToken
	}
	return t, nil
}

func signPayload(key []byte, raw string) string {
	payload := b64.EncodeToString([]byte(raw))
	return payload + "." + b64.EncodeToString(mac(key, payload))
}

// verifyParts checks the MAC and returns the payload's "|"-separated fields.
func verifyParts(key []byte, s string) ([]string, bool) {
	payload, sig, ok := strings.Cut(s, ".")
	if !ok {
		return nil, false
	}
	got, err := b64.DecodeString(sig)
	if err != nil || !hmac.Equal(got, mac(key, payload)) {
		return nil, false
	}
	raw, err := b64.DecodeString(payload)
	if err != nil {
		return nil, false
	}
	return strings.Split(string(raw), "|"), true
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
