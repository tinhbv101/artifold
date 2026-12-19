// Package importer turns Markdown, Notion, Word, Confluence and draw.io exports into live Artifold pages.
package importer

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
)

// Limits caps every input an import reads.
type Limits struct {
	Upload      int64
	Entries     int
	Total       int64
	TextFile    int64
	Image       int64
	XMLDepth    int
	XMLElements int
	Pages       int
}

var DefaultLimits = Limits{
	Upload:      50 << 20,
	Entries:     2000,
	Total:       200 << 20,
	TextFile:    20 << 20,
	Image:       150 << 10,
	XMLDepth:    256,
	XMLElements: 2_000_000,
	Pages:       2000,
}

var (
	ErrUnsafe   = errors.New("tệp nén có đường dẫn không an toàn, liên kết tượng trưng hoặc quá nhiều tệp")
	ErrBomb     = errors.New("tệp nén quá lớn khi giải nén")
	ErrFormat   = errors.New("không nhận ra định dạng tệp (hỗ trợ .md, .zip, .docx, .drawio, .html, .csv)")
	ErrTooLarge = errors.New("tệp quá lớn")

	errFileTooLarge = errors.New("tệp quá lớn")
	errMissing      = errors.New("không có trong tệp nén")
	errCorrupt      = errors.New("tệp hỏng")
)

type archive struct {
	zipped map[string]*zip.File
	plain  map[string][]byte
	left   int64
}

func cleanName(n string) (string, error) {
	n = strings.ReplaceAll(n, `\`, "/")
	if n == "" || strings.ContainsRune(n, 0) || strings.HasPrefix(n, "/") || (len(n) >= 2 && n[1] == ':') {
		return "", ErrUnsafe
	}
	if slices.Contains(strings.Split(n, "/"), "..") {
		return "", ErrUnsafe
	}
	return path.Clean(n), nil
}

func openZip(b []byte, lim Limits) (*archive, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, ErrFormat
	}
	if len(zr.File) > lim.Entries {
		return nil, ErrUnsafe
	}
	a := &archive{zipped: map[string]*zip.File{}, left: lim.Total}
	for _, f := range zr.File {
		name, err := cleanName(f.Name)
		if err != nil || f.Mode()&fs.ModeSymlink != 0 {
			return nil, ErrUnsafe
		}
		if f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/") {
			continue
		}
		if _, dup := a.zipped[name]; !dup {
			a.zipped[name] = f
		}
	}
	return a, nil
}

func single(name string, b []byte, lim Limits) *archive {
	return &archive{plain: map[string][]byte{path.Base(name): b}, left: lim.Total}
}

func (a *archive) names() []string {
	var out []string
	for n := range a.zipped {
		out = append(out, n)
	}
	for n := range a.plain {
		out = append(out, n)
	}
	slices.Sort(out)
	return out
}

func (a *archive) has(name string) bool {
	_, z := a.zipped[name]
	_, p := a.plain[name]
	return z || p
}

func (a *archive) inflate(r io.Reader, max int64) ([]byte, error) {
	budget := min(max, a.left)
	b, err := io.ReadAll(io.LimitReader(r, budget+1))
	if err != nil {
		return nil, errCorrupt
	}
	if int64(len(b)) > budget {
		a.left -= budget
		if budget < max {
			return nil, ErrBomb
		}
		return nil, errFileTooLarge
	}
	a.left -= int64(len(b))
	return b, nil
}

func (a *archive) read(name string, max int64) ([]byte, error) {
	if b, ok := a.plain[name]; ok {
		if int64(len(b)) > max {
			return nil, errFileTooLarge
		}
		return b, nil
	}
	f, ok := a.zipped[name]
	if !ok {
		return nil, errMissing
	}
	rc, err := f.Open()
	if err != nil {
		return nil, errCorrupt
	}
	defer rc.Close()
	return a.inflate(rc, max)
}
