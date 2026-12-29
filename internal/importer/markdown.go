package importer

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

func convertCSV(a *archive, name string, lim Limits) ([]output, error) {
	text, err := readText(a, name, lim)
	if err != nil {
		return nil, err
	}
	table, err := livedb.ParseSheetCSV([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("CSV lỗi: %w", err)
	}
	o := output{title: titleOf(name), kind: sheet.Kind.Name}
	if len(table.Rows) > maxCSVRows {
		table.Rows, table.RowsCut = table.Rows[:maxCSVRows], true
	}
	o.skipped = cutNotes(name, table, maxCSVRows, sheet.MaxCols)
	rows, long := table.SheetRows()
	o.skipped = append(o.skipped, longNote(name, long)...)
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

func cutNotes(name string, table livedb.CSV, rows, cols int) (out []Skipped) {
	if table.RowsCut {
		out = append(out, Skipped{name, fmt.Sprintf("chỉ nhập %d dòng đầu", rows)})
	}
	if table.ColsCut {
		out = append(out, Skipped{name, fmt.Sprintf("chỉ nhập %d cột đầu", cols)})
	}
	return out
}

func longNote(name string, n int) []Skipped {
	if n == 0 {
		return nil
	}
	return []Skipped{{name, fmt.Sprintf("%d ô quá dài nên bị cắt bớt", n)}}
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
	seed, left, err := livedb.SeedFromCSV(table)
	if err != nil {
		return nil, fmt.Errorf("CSV lỗi: %w", err)
	}
	o := output{title: titleOf(name), kind: livedb.Kind.Name, seed: seed, skipped: cutNotes(name, table, len(table.Rows)-1, livedb.MaxCSVCols)}
	if left.Unread > 0 {
		o.skipped = append(o.skipped, Skipped{name, fmt.Sprintf("%d ô bị bỏ vì cột không có tên", left.Unread)})
	}
	o.skipped = append(o.skipped, longNote(name, left.Long)...)
	return []output{o}, nil
}
