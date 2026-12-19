package pages

import (
	"os"
	"path/filepath"
	"regexp"
)

var shellToken = regexp.MustCompile(`^\s*(?:` +
	`(?i:<!doctype html>)|<html(?: lang="[A-Za-z-]{2,10}")?>|</html>|<head>|</head>|<body>|</body>|` +
	`<meta charset=(?:"(?i:utf-8)"|(?i:utf-8))(?: /)?>|<meta name="viewport" content="[^"<>&]*"(?: /)?>|` +
	`<title>[^<>]*</title>|` +
	`<link rel="stylesheet" href="_rt/[a-z0-9-]+@[0-9]+\.css"(?: /)?>|` +
	`<script src="_rt/[a-z0-9-]+@[0-9]+\.js"(?: defer)?></script>|` +
	`<div id="[a-z0-9-]+"></div>)`)

var (
	blankRest   = regexp.MustCompile(`^\s*$`)
	scriptStart = regexp.MustCompile(`^\s*<script`)
)

// PureShell reports whether index.html holds nothing but runtime tags, so the only script in the frame is the app's own runtime.
func PureShell(index []byte) bool {
	s, scripts := string(index), 0
	for {
		loc := shellToken.FindStringIndex(s)
		if loc == nil {
			return blankRest.MatchString(s) && scripts > 0
		}
		if scriptStart.MatchString(s[:loc[1]]) {
			scripts++
		}
		s = s[loc[1]:]
	}
}

const maxShellBytes = 64 << 10

// TrustedRuntime reports whether p's current index.html is a pure runtime shell; the caller has already authorized p.
func (s *Service) TrustedRuntime(p Page) bool {
	b, err := os.ReadFile(filepath.Join(s.versionDir(p.ID, p.CurrentVersion), "index.html"))
	return err == nil && len(b) <= maxShellBytes && PureShell(b)
}
