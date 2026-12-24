package content

import (
	"context"
	"fmt"
	"mime"
	"net/http"
	"os"
	"strconv"
	"time"

	"teampages/internal/pages"
)

// FormFileToken lets one member download one file of a form response until Exp; it reaches only /t/{token}/_ff/{File}.
type FormFileToken struct {
	File   string
	UserID int64
	Exp    time.Time
}

// SignFormFile signs "ff|file|uid|exp".
func SignFormFile(key []byte, t FormFileToken) string {
	return signPayload(key, fmt.Sprintf("ff|%s|%d|%d", t.File, t.UserID, t.Exp.Unix()))
}

func VerifyFormFile(key []byte, s string, now time.Time) (FormFileToken, error) {
	parts, ok := verifyParts(key, s)
	if !ok || len(parts) != 4 || parts[0] != "ff" || !pages.ValidFormFileID(parts[1]) {
		return FormFileToken{}, ErrBadToken
	}
	uid, err1 := strconv.ParseInt(parts[2], 10, 64)
	exp, err2 := strconv.ParseInt(parts[3], 10, 64)
	if err1 != nil || err2 != nil || uid <= 0 || !now.Before(time.Unix(exp, 0)) {
		return FormFileToken{}, ErrBadToken
	}
	return FormFileToken{File: parts[1], UserID: uid, Exp: time.Unix(exp, 0)}, nil
}

// FormFileStore opens a file for a member who may read its response now.
type FormFileStore interface {
	OpenFormFile(ctx context.Context, userID int64, id string) (pages.FormFile, *os.File, error)
}

// WithFormFiles serves /t/{token}/_ff/{id} from store, always as a download.
func WithFormFiles(store FormFileStore) Option { return func(o *options) { o.formFiles = store } }

func serveFormFile(w http.ResponseWriter, r *http.Request, store FormFileStore, key []byte, rawTok, id string, now time.Time) {
	t, err := VerifyFormFile(key, rawTok, now)
	if err != nil || t.File != id {
		writeJSONError(w, http.StatusForbidden, "forbidden")
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	f, file, err := store.OpenFormFile(r.Context(), t.UserID, id)
	if err != nil {
		attachmentError(w, r, err)
		return
	}
	defer file.Close()
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": f.Name}))
	http.ServeContent(w, r, "", f.CreatedAt, file)
}
