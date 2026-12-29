package importer

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"strings"
	"unicode/utf8"

	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

const (
	maxCSVRows = 2000
	maxCSVCols = sheet.MaxCols
)

var (
	mdImageRe = regexp.MustCompile(`!\[([^\]\n]*)\]\(([^)\s]+)(?:\s+"[^"\n]*")?\)`)
	mdLinkRe  = regexp.MustCompile(`\[([^\]\n]*)\]\(([^)\s]+)(?:\s+"[^"\n]*")?\)`)
)

func readText(a *archive, name string, lim Limits) (string, error) {
	b, err := a.read(name, lim.TextFile)
	if err != nil {
		return "", err
	}
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if !utf8.Valid(b) {
		return "", errors.New("không phải văn bản UTF-8")
	}
	return string(b), nil
}

func convertMarkdown(a *archive, name string, lim Limits) ([]output, error) {
	md, err := readText(a, name, lim)
	if err != nil {
		return nil, err
	}
	dir := path.Dir(name)
	o := output{title: titleOf(name), kind: doc.Kind.Name}
	var fail error
	md = mdImageRe.ReplaceAllStringFunc(md, func(m string) string {
		sub := mdImageRe.FindStringSubmatch(m)
		if strings.HasPrefix(sub[2], "data:") || isWebHref(sub[2]) || fail != nil {
			return m
		}
		p, ok := archivePath(dir, sub[2])
		if !ok {
			o.skipped = append(o.skipped, Skipped{sub[2], "không tìm thấy ảnh"})
			return ""
		}
		blk, skip, err := imageBlock(a, p, sub[1], lim)
		if err != nil {
			fail = err
			return ""
		}
		if skip != nil {
			o.skipped = append(o.skipped, *skip)
			return ""
		}
		return "\n\n![" + strings.NewReplacer("[", "", "]", "").Replace(blk.Alt) + "](" + blk.Src + ")\n\n"
	})
	if fail != nil {
		return nil, fail
	}
	md = rewriteLinks(md, dir)
	read, notes := doc.ReadNewPage(md)
	for _, who := range notes.Names {
		o.skipped = append(o.skipped, Skipped{who, "người được nêu tên không được ghi khi nhập"})
	}
	if notes.Links > 0 {
		o.skipped = append(o.skipped, Skipped{name, fmt.Sprintf("%d liên kết đến quyết định trong cùng tệp bị bỏ", notes.Links)})
	}
	blocks, skipped := fitBlocks(name, read)
	o.blocks, o.skipped = blocks, append(o.skipped, skipped...)
	return []output{o}, nil
}

func rewriteLinks(md, dir string) string {
	var b strings.Builder
	last := 0
	for _, m := range mdLinkRe.FindAllStringSubmatchIndex(md, -1) {
		if m[0] > 0 && md[m[0]-1] == '!' {
			continue
		}
		href := md[m[4]:m[5]]
		if isWebHref(href) || strings.HasPrefix(href, "data:") {
			continue
		}
		b.WriteString(md[last:m[0]])
		text := md[m[2]:m[3]]
		if h := refHref(dir, href); h != "" {
			b.WriteString("[" + text + "](" + h + ")")
		} else {
			b.WriteString(text)
		}
		last = m[1]
	}
	b.WriteString(md[last:])
	return b.String()
}

func tabName(title string) string {
	n := strings.Map(func(r rune) rune {
		if strings.ContainsRune(`'![]*?/\:`, r) {
			return -1
		}
		return r
	}, title)
	if n = truncate(strings.TrimSpace(n), 60); sheet.ValidTabName(n) {
		return n
	}
	return "Dữ liệu"
}

func cellInput(s string) any {
	if s == "" {
		return nil
	}
	s = truncate(s, sheet.MaxInputRunes-1)
	if strings.HasPrefix(s, "=") || strings.HasPrefix(s, "'") {
		return "'" + s
	}
	return s
}

func convertCSV(a *archive, name string, lim Limits) ([]output, error) {
	text, err := readText(a, name, lim)
	if err != nil {
		return nil, err
	}
	o := output{title: titleOf(name), kind: sheet.Kind.Name}
	r := csv.NewReader(strings.NewReader(text))
	r.LazyQuotes, r.FieldsPerRecord = true, -1
	var rows [][]any
	wide := false
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("CSV lỗi: %w", err)
		}
		if len(rows) == maxCSVRows {
			o.skipped = append(o.skipped, Skipped{name, fmt.Sprintf("chỉ nhập %d dòng đầu", maxCSVRows)})
			break
		}
		if len(rec) > maxCSVCols {
			rec = rec[:maxCSVCols]
			wide = true
		}
		row := make([]any, len(rec))
		for i, c := range rec {
			row[i] = cellInput(c)
		}
		rows = append(rows, row)
	}
	if wide {
		o.skipped = append(o.skipped, Skipped{name, fmt.Sprintf("chỉ nhập %d cột đầu", maxCSVCols)})
	}
	tab, err := json.Marshal(rows)
	if err != nil {
		return nil, err
	}
	o.tab = tabName(o.title)
	name0, err := json.Marshal(o.tab)
	if err != nil {
		return nil, err
	}
	o.seed = []byte(`{"tabs":{` + string(name0) + `:` + string(tab) + `}}`)
	return []output{o}, nil
}

func convertCSVDB(a *archive, name string, lim Limits) ([]output, error) {
	text, err := readText(a, name, lim)
	if err != nil {
		return nil, err
	}
	table, err := livedb.ParseCSV([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("CSV lỗi: %w", err)
	}
	seed, err := livedb.SeedFromCSV(table)
	if err != nil {
		return nil, fmt.Errorf("CSV lỗi: %w", err)
	}
	return []output{{title: titleOf(name), kind: livedb.Kind.Name, seed: seed}}, nil
}
