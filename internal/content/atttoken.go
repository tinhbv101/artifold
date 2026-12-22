package content

import (
	"fmt"
	"strconv"
	"time"
)

// AttachmentToken lets one member read one attachment until Exp; Comments also lets the viewer read and write its comments.
// It reaches only /t/{token}/_att/{AttID}/…, never page files, data or live routes.
type AttachmentToken struct {
	PageID   string
	AttID    int64
	UserID   int64
	Comments bool
	Exp      time.Time
}

// SignAttachment signs "att|page|att|uid|exp|mode"; the leading tag keeps it from parsing as a content or live token.
func SignAttachment(key []byte, t AttachmentToken) string {
	mode := "d"
	if t.Comments {
		mode = "c"
	}
	return signPayload(key, fmt.Sprintf("att|%s|%d|%d|%d|%s", t.PageID, t.AttID, t.UserID, t.Exp.Unix(), mode))
}

func VerifyAttachment(key []byte, s string, now time.Time) (AttachmentToken, error) {
	parts, ok := verifyParts(key, s)
	if !ok || len(parts) != 6 || parts[0] != "att" || (parts[5] != "d" && parts[5] != "c") {
		return AttachmentToken{}, ErrBadToken
	}
	att, err1 := strconv.ParseInt(parts[2], 10, 64)
	uid, err2 := strconv.ParseInt(parts[3], 10, 64)
	exp, err3 := strconv.ParseInt(parts[4], 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || att <= 0 || uid <= 0 || !now.Before(time.Unix(exp, 0)) {
		return AttachmentToken{}, ErrBadToken
	}
	return AttachmentToken{PageID: parts[1], AttID: att, UserID: uid, Comments: parts[5] == "c", Exp: time.Unix(exp, 0)}, nil
}
