package pages

import (
	"errors"
	"io/fs"
	"mime"
	"os"
	"path/filepath"
	"regexp"
	"strings"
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

// TrustedRuntime reports whether p's current version is a pure runtime shell; the caller has already authorized p.
func (s *Service) TrustedRuntime(p Page) bool { return s.ShellVersion(p.ID, p.CurrentVersion) }

var errActiveFile = errors.New("active file")

// ShellVersion reports whether a version's index.html is a pure runtime shell and no other file in it is a document
// a browser would run scripts in, so a content token for the version never reaches a page author's script.
func (s *Service) ShellVersion(id string, version int) bool {
	dir := s.versionDir(id, version)
	b, err := os.ReadFile(filepath.Join(dir, "index.html"))
	if err != nil || len(b) > maxShellBytes || !PureShell(b) {
		return false
	}
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || p == filepath.Join(dir, "index.html") {
			return err
		}
		if t := mime.TypeByExtension(filepath.Ext(p)); strings.Contains(t, "html") || strings.Contains(t, "xml") {
			return errActiveFile
		}
		return nil
	}) == nil
}
