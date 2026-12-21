package importer

import (
	"bytes"
	"path"
	"strings"
	"unicode/utf8"
)

type item struct {
	path   string
	format string
}

type plan struct {
	a       *archive
	items   []item
	format  string
	skipped []Skipped
}

var (
	singleFormats = map[string]string{".md": "md", ".markdown": "md", ".txt": "md", ".csv": "csv", ".html": "html", ".htm": "html", ".drawio": "drawio", ".xml": "drawio"}
	zipFormats    = map[string]string{".md": "md", ".markdown": "md", ".csv": "csv", ".html": "html", ".htm": "html", ".drawio": "drawio"}
	resourceExts  = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true, ".css": true, ".js": true,
		".woff": true, ".woff2": true, ".ttf": true, ".eot": true, ".ico": true, ".bmp": true, ".emf": true, ".wmf": true, ".map": true, ".json": true}
	formatLabels = map[string]string{"md": "Markdown", "csv": "CSV", "html": "HTML", "drawio": "draw.io", "docx": "Word"}
)

func isZip(b []byte) bool {
	return bytes.HasPrefix(b, []byte("PK\x03\x04")) || bytes.HasPrefix(b, []byte("PK\x05\x06"))
}

func detect(name string, data []byte, lim Limits) (*plan, error) {
	if int64(len(data)) > lim.Upload {
		return nil, ErrTooLarge
	}
	name = path.Base(strings.ReplaceAll(name, `\`, "/"))
	ext := strings.ToLower(path.Ext(name))
	if isZip(data) {
		a, err := openZip(data, lim)
		if err != nil {
			return nil, err
		}
		if ext == ".docx" || a.has("word/document.xml") {
			return &plan{a: a, items: []item{{name, "docx"}}, format: formatLabels["docx"]}, nil
		}
		return zipPlan(a)
	}
	format, ok := singleFormats[ext]
	if !ok {
		head := data[:min(len(data), 2048)]
		if !bytes.Contains(head, []byte("<mxfile")) && !bytes.Contains(head, []byte("<mxGraphModel")) {
			return nil, ErrFormat
		}
		format = "drawio"
	}
	if format != "drawio" && !utf8.Valid(data) {
		return nil, ErrFormat
	}
	a := single(name, data, lim)
	return &plan{a: a, items: []item{{path.Base(name), format}}, format: formatLabels[format]}, nil
}

func hidden(name string) bool {
	for _, s := range strings.Split(name, "/") {
		if strings.HasPrefix(s, ".") || s == "__MACOSX" {
			return true
		}
	}
	return false
}

func zipPlan(a *archive) (*plan, error) {
	p := &plan{a: a, format: "Tệp nén"}
	names := a.names()
	notion, html := false, false
	for _, n := range names {
		ext := strings.ToLower(path.Ext(n))
		format, ok := zipFormats[ext]
		switch {
		case hidden(n):
		case ok && format == "csv" && !strings.HasSuffix(strings.TrimSuffix(n, path.Ext(n)), "_all") &&
			a.has(strings.TrimSuffix(n, path.Ext(n))+"_all"+path.Ext(n)):
			p.skipped = append(p.skipped, Skipped{n, "đã nhập bản đầy đủ (_all) của bảng này"})
		case ok:
			p.items = append(p.items, item{n, format})
			notion = notion || notionIDRe.MatchString(strings.TrimSuffix(path.Base(n), path.Ext(n)))
			html = html || format == "html"
		case ext == ".docx":
			p.skipped = append(p.skipped, Skipped{n, "tệp Word trong tệp nén chưa được hỗ trợ, hãy tải lên riêng"})
		case resourceExts[ext]:
		default:
			p.skipped = append(p.skipped, Skipped{n, "định dạng không hỗ trợ"})
		}
	}
	if len(p.items) == 0 {
		return nil, ErrFormat
	}
	switch {
	case notion:
		p.format = "Notion"
	case html:
		p.format = "Confluence"
	}
	return p, nil
}

func convert(a *archive, it item, lim Limits) ([]output, error) {
	switch it.format {
	case "md":
		return convertMarkdown(a, it.path, lim)
	case "csv":
		return convertCSV(a, it.path, lim)
	case "csvdb":
		return convertCSVDB(a, it.path, lim)
	case "html":
		return convertHTML(a, it.path, lim)
	case "docx":
		return convertDocx(a, it.path, lim)
	case "drawio":
		return convertDrawio(a, it.path, lim)
	}
	return nil, ErrFormat
}
