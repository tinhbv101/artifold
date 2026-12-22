package content

import (
	"bytes"
	"io"
	"log"
	"net/http"

	"teampages/internal/i18n"
)

const maxShellBytes = 1 << 20

var catalogTag = []byte(`<script src="_rt/` + i18n.RuntimeScriptName + `"></script>`)

// viewerLang is the member's saved language, or the browser's for public and render tokens.
func (o options) viewerLang(r *http.Request, tok Token) string {
	if tok.UserID != 0 && o.userLang != nil {
		lang, err := o.userLang(r.Context(), tok.UserID)
		if err != nil {
			log.Printf("content: language of user %d: %v", tok.UserID, err)
		}
		return i18n.Normalize(lang)
	}
	return i18n.FromAcceptLanguage(r.Header.Get("Accept-Language"))
}

// withRuntimeCatalog inserts the catalog script right after <head> of a runtime shell; other HTML is left alone.
func withRuntimeCatalog(f io.Reader, size int64) ([]byte, bool) {
	if size > maxShellBytes {
		return nil, false
	}
	b, err := io.ReadAll(f)
	if err != nil || !bytes.Contains(b, []byte(`src="_rt/`)) {
		return nil, false
	}
	i := bytes.Index(bytes.ToLower(b), []byte("<head>"))
	if i < 0 {
		return nil, false
	}
	i += len("<head>")
	if i < len(b) && b[i] == '\n' {
		i++
	}
	out := make([]byte, 0, len(b)+len(catalogTag)+1)
	out = append(append(append(append(out, b[:i]...), catalogTag...), '\n'), b[i:]...)
	return out, true
}
