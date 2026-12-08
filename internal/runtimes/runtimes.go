// Package runtimes serves the shared JS/CSS files pages load from /t/{token}/_rt/{name}.
package runtimes

import (
	"bytes"
	"embed"
	"net/http"
	"path"
	"time"
)

//go:embed files
var embedded embed.FS

// Looked up by exact name, so traversal, subpaths, directories and case variants all miss.
var byName, names = load()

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
		m[e.Name()] = b
		ns = append(ns, e.Name()) // ReadDir is already sorted
	}
	return m, ns
}

// Pinned rather than mime.TypeByExtension, which /etc/mime.types can override (e.g. .js as application/javascript).
var contentTypes = map[string]string{
	".js":  "text/javascript; charset=utf-8",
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

// Serve writes the named runtime file, or a plain 404.
func Serve(w http.ResponseWriter, r *http.Request, name string) {
	b, ok := byName[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType(name))
	// Names carry a major version, so content under one name may be cached forever.
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
}
