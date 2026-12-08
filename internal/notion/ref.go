package notion

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
)

var errBadRef = errors.New("not a Notion id or link")

const idPattern = `([0-9a-fA-F]{32}|[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})`

var (
	bareID = regexp.MustCompile(`^` + idPattern + `$`)
	// Anchored at the end so a hex-looking title before the id cannot be picked.
	slugID = regexp.MustCompile(`(?:^|-)` + idPattern + `$`)
)

// ParseRef returns the 32 lowercase hex digits of a Notion id, dashed UUID or Notion link.
func ParseRef(s string) (string, error) {
	s = strings.TrimSpace(s)
	if bareID.MatchString(s) {
		return normalize(s), nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" || !notionHost(u.Hostname()) {
		return "", errBadRef
	}
	segs := strings.Split(strings.TrimRight(u.Path, "/"), "/")
	m := slugID.FindStringSubmatch(segs[len(segs)-1])
	if m == nil {
		return "", errBadRef
	}
	return normalize(m[1]), nil
}

func normalize(id string) string {
	return strings.ToLower(strings.ReplaceAll(id, "-", ""))
}

func notionHost(h string) bool {
	switch strings.ToLower(h) {
	case "notion.so", "www.notion.so", "notion.com", "www.notion.com", "app.notion.com":
		return true
	}
	return strings.HasSuffix(strings.ToLower(h), ".notion.site")
}
