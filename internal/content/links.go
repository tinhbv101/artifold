package content

import (
	_ "embed"
	"errors"
	"io"
	"strings"
)

//go:embed links.js
var linksJS string

// linkScript opens links that leave a page in a new tab: most sites, the app included, refuse to be shown inside its frame.
var linkScript = "\n<script>" + strings.TrimSpace(linksJS) + "</script>\n"

// withLinkScript returns the HTML of f, size bytes long, with linkScript at its end, or f as it is when it is UTF-16 text.
func withLinkScript(f io.ReadSeeker, size int64) (io.ReadSeeker, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(f, head); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	if string(head) == "\xff\xfe" || string(head) == "\xfe\xff" {
		return f, nil
	}
	return &tailed{f: f, size: size, tail: linkScript}, nil
}

// tailed reads f, size bytes long, and then tail, without holding f in memory.
type tailed struct {
	f        io.ReadSeeker
	size, at int64
	tail     string
}

func (t *tailed) Read(p []byte) (n int, err error) {
	switch end := t.size + int64(len(t.tail)); {
	case t.at >= end:
		return 0, io.EOF
	case t.at >= t.size:
		n = copy(p, t.tail[t.at-t.size:])
	default:
		n, err = t.f.Read(p[:min(int64(len(p)), t.size-t.at)])
		if errors.Is(err, io.EOF) {
			err = io.ErrUnexpectedEOF
		}
	}
	t.at += int64(n)
	return n, err
}

func (t *tailed) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += t.at
	case io.SeekEnd:
		offset += t.size + int64(len(t.tail))
	}
	if _, err := t.f.Seek(min(offset, t.size), io.SeekStart); err != nil {
		return 0, err
	}
	t.at = offset
	return offset, nil
}
