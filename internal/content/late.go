package content

import (
	"context"
	"net/http"
	"time"
)

// LateFiles is how long after its token expired an open page may still load its own files, checked again on every request.
// Live data and opening an address on its own are left out, so an address someone copied still ends with its token.
const LateFiles = 12 * time.Hour

// WithLateFiles lets a page that stays open load its files for LateFiles after its token expired. allowed reports whether the
// token's sign-in session still exists and its user can still open the page. Without it an expired token is refused.
func WithLateFiles(allowed func(ctx context.Context, tok Token) bool) Option {
	return func(o *options) { o.late = allowed }
}

// verifyFile is Verify for a page's own files. A late public token needs the generation of its link, which the caller checks.
func (o options) verifyFile(r *http.Request, key []byte, raw string, data bool, now time.Time) (Token, error) {
	tok, err := Verify(key, raw, now)
	if err == nil || o.late == nil || data || r.Header.Get("Sec-Fetch-Dest") == "document" {
		return tok, err
	}
	if tok, err = Verify(key, raw, now.Add(-LateFiles)); err != nil {
		return Token{}, err
	}
	switch {
	case tok.Render || tok.Snapshot > 0:
	case tok.Public:
		if tok.LinkGen != 0 {
			return tok, nil
		}
	case tok.Session != 0 && o.late(r.Context(), tok):
		return tok, nil
	}
	return Token{}, ErrBadToken
}
