// Package runtimes serves the shared JS/CSS files pages load from /t/{token}/_rt/{name}.
package runtimes

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"net/http"
	"path"
	"regexp"
	"time"

	"teampages/internal/i18n"
)

//go:embed files
var embedded embed.FS

//go:embed tokens.css
var tokens []byte

// Looked up by exact name, so traversal, subpaths, directories and case variants all miss.
var byName, names = load()

// Build names this set of files, so that a tab left open on an older set can be told.
var Build = build()

var themed = map[string]map[string][]byte{"light": pinTheme("light", "(max-width:0)"), "dark": pinTheme("dark", "(min-width:0)")}

var (
	darkQuery   = regexp.MustCompile(`\(prefers-color-scheme: ?dark\)`)
	colorScheme = regexp.MustCompile(`color-scheme: ?light dark`)
)

func pinTheme(theme, query string) map[string][]byte {
	m := map[string][]byte{}
	for name, b := range byName {
		if path.Ext(name) == ".css" {
			m[name] = colorScheme.ReplaceAll(darkQuery.ReplaceAll(b, []byte(query)), []byte("color-scheme:"+theme))
		}
	}
	return m
}

func build() string {
	h := sha256.New()
	for _, n := range names {
		h.Write([]byte(n))
		h.Write(byName[n])
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

func load() (map[string][]byte, []string) {
	entries, err := embedded.ReadDir("files")
	if err != nil {
		panic(err)
	}
	m := make(map[string][]byte, len(entries))
	var ns []string
	for _, e := range entries {
		b, err := embedded.ReadFile("files/" + e.Name())
		if err != nil {
			panic(err)
		}
		if path.Ext(e.Name()) == ".css" && bytes.Contains(b, []byte(":root")) && bytes.Contains(b, []byte("var(--tp-")) {
			b = append(bytes.Clone(tokens), b...)
		}
		m[e.Name()] = b
		ns = append(ns, e.Name()) // ReadDir is already sorted
	}
	m[i18n.RuntimeScriptName] = i18n.Script(i18n.EN)
	return m, ns
}

// Pinned rather than mime.TypeByExtension, which /etc/mime.types can override (e.g. .js as application/javascript).
var contentTypes = map[string]string{
	".js":  "text/javascript; charset=utf-8",
	".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8",
}

func contentType(name string) string {
	if ct, ok := contentTypes[path.Ext(name)]; ok {
		return ct
	}
	return "application/octet-stream"
}

// Names returns the served runtime names, sorted.
func Names() []string { return append([]string(nil), names...) }

// Serve writes the named runtime file, or a plain 404. Theme "light" or "dark" pins stylesheets to that theme;
// any other value leaves them following the device.
func Serve(w http.ResponseWriter, r *http.Request, name, theme string) {
	b, ok := themed[theme][name]
	if !ok {
		b, ok = byName[name]
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType(name))
	// Names carry a major version, so content under one name may be cached forever.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}
