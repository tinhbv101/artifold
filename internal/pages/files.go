package pages

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxPathBytes = 512

type File struct {
	Path string
	Data []byte
}

type Limits struct {
	MaxFileBytes, MaxVersionBytes int64
	MaxFiles                      int
}

// ValidatePath accepts only clean relative slash paths.
func ValidatePath(p string) error {
	switch {
	case p == "" || len(p) > maxPathBytes:
		return fmt.Errorf("%w: path length %d", ErrInvalid, len(p))
	case !utf8.ValidString(p):
		return fmt.Errorf("%w: path is not UTF-8", ErrInvalid)
	case strings.ContainsFunc(p, func(r rune) bool { return r == '\\' || unicode.IsControl(r) }):
		return fmt.Errorf("%w: path %q has a backslash or control character", ErrInvalid, p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." {
			return fmt.Errorf("%w: path %q", ErrInvalid, p)
		}
	}
	return nil
}

// NormalizeUpload validates an upload and strips a single folder wrapping every file.
func NormalizeUpload(files []File, lim Limits) ([]File, error) {
	if len(files) > lim.MaxFiles {
		return nil, fmt.Errorf("%w: %d files, max %d", ErrInvalid, len(files), lim.MaxFiles)
	}
	var total int64
	for _, f := range files {
		if err := ValidatePath(f.Path); err != nil {
			return nil, err
		}
		size := int64(len(f.Data))
		if size > lim.MaxFileBytes {
			return nil, fmt.Errorf("%w: %s is %d bytes, max %d", ErrInvalid, f.Path, size, lim.MaxFileBytes)
		}
		total += size
	}
	if total > lim.MaxVersionBytes {
		return nil, fmt.Errorf("%w: upload is %d bytes, max %d", ErrInvalid, total, lim.MaxVersionBytes)
	}
	prefix := commonTopFolder(files)
	out := make([]File, len(files))
	seen := make(map[string]bool, len(files))
	for i, f := range files {
		p := strings.TrimPrefix(f.Path, prefix)
		if strings.HasPrefix(p, "_data/") {
			return nil, fmt.Errorf("%w: the _data folder is reserved", ErrInvalid)
		}
		if strings.HasPrefix(p, "_rt/") {
			return nil, fmt.Errorf("%w: the _rt folder is reserved", ErrInvalid)
		}
		if seen[p] {
			return nil, fmt.Errorf("%w: duplicate path %q", ErrInvalid, p)
		}
		seen[p] = true
		out[i] = File{Path: p, Data: f.Data}
	}
	for p := range seen {
		for dir := p; strings.Contains(dir, "/"); {
			dir = dir[:strings.LastIndex(dir, "/")]
			if seen[dir] {
				return nil, fmt.Errorf("%w: %q is both a file and a folder", ErrInvalid, dir)
			}
		}
	}
	if !seen["index.html"] {
		return nil, fmt.Errorf("%w: index.html is required at the root", ErrInvalid)
	}
	return out, nil
}

// Unwrapped is files without the single folder that wraps them, when index.html sits at the top of that folder.
func Unwrapped(files []File) []File {
	prefix := commonTopFolder(files)
	if !slices.ContainsFunc(files, func(f File) bool { return f.Path == prefix+"index.html" }) {
		return files
	}
	out := make([]File, len(files))
	for i, f := range files {
		out[i] = File{Path: strings.TrimPrefix(f.Path, prefix), Data: f.Data}
	}
	return out
}

// commonTopFolder returns "dir/" when every file sits under the same top folder, else "".
func commonTopFolder(files []File) string {
	if len(files) == 0 {
		return ""
	}
	top, _, ok := strings.Cut(files[0].Path, "/")
	if !ok {
		return ""
	}
	for _, f := range files[1:] {
		if t, _, ok := strings.Cut(f.Path, "/"); !ok || t != top {
			return ""
		}
	}
	return top + "/"
}

// writeTree writes files under a new random folder in dataDir/tmp and returns its path.
func writeTree(tmpRoot string, files []File) (string, error) {
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(tmpRoot, "up-")
	if err != nil {
		return "", err
	}
	for _, f := range files {
		dst := filepath.Join(dir, filepath.FromSlash(f.Path))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
		if err := os.WriteFile(dst, f.Data, 0o644); err != nil {
			os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// readTree reads every regular file under dir as slash paths.
func readTree(dir string) ([]File, error) {
	var out []File
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out = append(out, File{Path: filepath.ToSlash(rel), Data: data})
		return nil
	})
	return out, err
}
