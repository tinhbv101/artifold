package importer

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

// Skipped is one piece of input the import left out.
type Skipped struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

type output struct {
	title   string
	kind    string
	blocks  []doc.Block
	seed    []byte
	tab     string
	skipped []Skipped
}

const refPrefix = "https://ref.invalid/"

var (
	notionIDRe = regexp.MustCompile(`(?i)\s+[0-9a-f]{32}(_all)?$`)
	spaceRe    = regexp.MustCompile(`\s+`)
)

func cleanSegment(s string) string {
	return strings.TrimSpace(notionIDRe.ReplaceAllString(strings.TrimSpace(s), ""))
}

func titleOf(name string) string {
	base := path.Base(name)
	if ext := path.Ext(base); ext != "" {
		base = strings.TrimSuffix(base, ext)
	}
	base = strings.TrimSuffix(cleanSegment(base), "_all")
	if base == "" {
		return "Không tên"
	}
	return truncate(base, 200)
}

func folderOf(name string) []string {
	dir := path.Dir(name)
	if dir == "." {
		return nil
	}
	var out []string
	for _, s := range strings.Split(dir, "/") {
		if s = cleanSegment(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

func isWebHref(h string) bool {
	l := strings.ToLower(h)
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "mailto:")
}

func archivePath(dir, href string) (string, bool) {
	href = strings.TrimSpace(href)
	if i := strings.IndexAny(href, "#?"); i >= 0 {
		href = href[:i]
	}
	if href == "" || strings.Contains(href, ":") || strings.HasPrefix(href, "/") {
		return "", false
	}
	if u, err := url.PathUnescape(href); err == nil {
		href = u
	}
	p := path.Join(dir, href)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	return p, true
}

func refHref(dir, href string) string {
	if isWebHref(href) {
		if doc.ValidHref(href) {
			return href
		}
		return ""
	}
	p, ok := archivePath(dir, href)
	if !ok {
		return ""
	}
	return refPrefix + url.PathEscape(p)
}

var imageTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp", ".svg": "image/svg+xml"}

func imageBlock(a *archive, name, alt string, lim Limits) (doc.Block, *Skipped, error) {
	mime, ok := imageTypes[strings.ToLower(path.Ext(name))]
	if !ok {
		return doc.Block{}, &Skipped{name, "định dạng ảnh không hỗ trợ (chỉ png, jpeg, webp, svg)"}, nil
	}
	b, err := a.read(name, lim.Image)
	switch {
	case errors.Is(err, ErrBomb):
		return doc.Block{}, nil, err
	case errors.Is(err, errFileTooLarge):
		return doc.Block{}, &Skipped{name, fmt.Sprintf("ảnh quá lớn (tối đa %d KB)", lim.Image>>10)}, nil
	case err != nil:
		return doc.Block{}, &Skipped{name, "không tìm thấy ảnh"}, nil
	}
	src := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(b)
	if !live.ValidImageSrc(src) {
		return doc.Block{}, &Skipped{name, "ảnh quá lớn"}, nil
	}
	return doc.Block{Type: "image", Src: src, Alt: truncate(alt, 300)}, nil, nil
}

type builder struct {
	out     []doc.Block
	cur     *doc.Block
	cell    *[]doc.Run
	skipped []Skipped
}

func (b *builder) start(typ string, level int) {
	b.flush()
	if b.cell != nil {
		if len(*b.cell) > 0 {
			*b.cell = append(*b.cell, doc.Run{T: "\n"})
		}
		return
	}
	b.cur = &doc.Block{Type: typ, Level: level}
}

func (b *builder) text(s string, r doc.Run) {
	if s == "" {
		return
	}
	r.T = s
	if b.cell != nil {
		*b.cell = append(*b.cell, r)
		return
	}
	if b.cur == nil {
		b.cur = &doc.Block{Type: "paragraph"}
	}
	b.cur.Runs = append(b.cur.Runs, r)
}

func (b *builder) flush() {
	c := b.cur
	b.cur = nil
	if c == nil {
		return
	}
	if c.Type != "code" {
		c.Runs = trimRuns(c.Runs)
	}
	c.Runs = doc.Normalize(c.Runs)
	if len(c.Runs) == 0 && c.Type != "code" {
		return
	}
	b.out = append(b.out, *c)
}

func (b *builder) add(blk doc.Block) {
	b.flush()
	b.out = append(b.out, blk)
}

func trimRuns(runs []doc.Run) []doc.Run {
	for len(runs) > 0 && strings.TrimSpace(runs[0].T) == "" {
		runs = runs[1:]
	}
	for len(runs) > 0 && strings.TrimSpace(runs[len(runs)-1].T) == "" {
		runs = runs[:len(runs)-1]
	}
	if len(runs) == 0 {
		return nil
	}
	out := append([]doc.Run(nil), runs...)
	out[0].T = strings.TrimLeft(out[0].T, " \t\n")
	out[len(out)-1].T = strings.TrimRight(out[len(out)-1].T, " \t\n")
	return out
}

func collapse(s string) string { return spaceRe.ReplaceAllString(s, " ") }

func capRuns(runs []doc.Run, max int) ([]doc.Run, bool) {
	total, cut := 0, false
	var out []doc.Run
	for _, r := range runs {
		n := utf8.RuneCountInString(r.T)
		if total+n > max {
			r.T = truncate(r.T, max-total)
			cut = true
		}
		total += utf8.RuneCountInString(r.T)
		if r.T != "" {
			out = append(out, r)
		}
		if cut || len(out) >= doc.MaxRuns {
			return out, cut || len(out) < len(runs)
		}
	}
	return out, cut
}

func fitBlocks(name string, blocks []doc.Block) ([]doc.Block, []Skipped) {
	var out []doc.Block
	var skipped []Skipped
	note := func(reason string) { skipped = append(skipped, Skipped{name, reason}) }
	for _, b := range blocks {
		var cut bool
		b.Runs, cut = capRuns(b.Runs, doc.MaxTextRunes)
		if cut {
			note(fmt.Sprintf("một đoạn dài hơn %d ký tự bị cắt bớt", doc.MaxTextRunes))
		}
		if b.Type == "table" {
			if b, cut = fitTable(b); cut {
				note(fmt.Sprintf("bảng lớn hơn %d hàng × %d cột bị cắt bớt", doc.MaxTableRows, doc.MaxTableCols))
			}
			if len(b.Rows) == 0 {
				continue
			}
		}
		if len(out) >= doc.MaxRecords-1 {
			note(fmt.Sprintf("tài liệu dài hơn %d khối, phần sau bị bỏ", doc.MaxRecords-1))
			break
		}
		out = append(out, b)
	}
	return out, skipped
}

func fitTable(b doc.Block) (doc.Block, bool) {
	cut := len(b.Rows) > doc.MaxTableRows
	rows := b.Rows[:min(len(b.Rows), doc.MaxTableRows)]
	width := 0
	for _, r := range rows {
		width = max(width, min(len(r), doc.MaxTableCols))
	}
	out := make([][][]doc.Run, 0, len(rows))
	for _, r := range rows {
		cut = cut || len(r) > doc.MaxTableCols
		row := make([][]doc.Run, width)
		for j := range row {
			if j < len(r) {
				var c bool
				row[j], c = capRuns(r[j], max(100, 60000/max(1, width*len(rows))))
				cut = cut || c
			}
			if row[j] == nil {
				row[j] = []doc.Run{}
			}
		}
		out = append(out, row)
	}
	if width == 0 {
		out = nil
	}
	b.Rows = out
	return b, cut
}
