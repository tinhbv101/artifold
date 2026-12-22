package content

import (
	"log"
	"net/http"
	"strings"
)

// WithTheme marks a content token's path segment so the runtime loads in that theme whoever reads it; relative URLs keep it.
// The mark is not signed: it only picks a stylesheet.
func WithTheme(token, theme string) string { return token + "~" + theme }

func cutTheme(segment string) (token, theme string) {
	token, theme, _ = strings.Cut(segment, "~")
	return token, theme
}

// viewerTheme is the theme the URL asks for, else the member's saved one. Render tokens are always light, so thumbnails and exports are too.
func (o options) viewerTheme(r *http.Request, tok Token, asked string) string {
	if tok.Render {
		return "light"
	}
	if asked != "" || tok.UserID == 0 || o.userTheme == nil {
		return asked
	}
	theme, err := o.userTheme(r.Context(), tok.UserID)
	if err != nil {
		log.Printf("content: theme of user %d: %v", tok.UserID, err)
	}
	return theme
}
