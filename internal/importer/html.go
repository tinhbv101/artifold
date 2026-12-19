package importer

import (
	"encoding/xml"
	"path"
	"regexp"
	"strings"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

var scriptRe = regexp.MustCompile(`(?is)<script\b.*?</script\s*>|<style\b.*?</style\s*>`)

type htmlConv struct {
	a        *archive
	lim      Limits
	dir      string
	b        builder
	main     bool
	inside   int
	inTitle  bool
	title    strings.Builder
	bold     int
	ital     int
	code     int
	pre      int
	links    []string
	lists    []string
	quote    int
	tables   int
	rows     [][][]doc.Run
	row      [][]doc.Run
	cellRuns []doc.Run
	stop     error
}

func convertHTML(a *archive, name string, lim Limits) ([]output, error) {
	text, err := readText(a, name, lim)
	if err != nil {
		return nil, err
	}
	text = scriptRe.ReplaceAllString(text, "")
	c := &htmlConv{a: a, lim: lim, dir: path.Dir(name), main: strings.Contains(text, `id="main-content"`)}
	if !c.main {
		c.inside = 1
	}
	if err := scanXML(strings.NewReader(text), true, lim, c.token); err != nil {
		return nil, err
	}
	c.b.flush()
	title := collapse(strings.TrimSpace(c.title.String()))
	if _, after, ok := strings.Cut(title, " : "); ok {
		title = strings.TrimSpace(after)
	}
	if title == "" {
		title = titleOf(name)
	}
	blocks, skipped := fitBlocks(name, c.b.out)
	return []output{{title: truncate(title, 200), kind: doc.Kind.Name, blocks: blocks, skipped: append(c.b.skipped, skipped...)}}, nil
}

func (c *htmlConv) token(tok xml.Token) error {
	switch t := tok.(type) {
	case xml.StartElement:
		if c.inside > 0 {
			c.inside++
			c.start(t)
		} else if attr(t, "id") == "main-content" {
			c.inside = 1
		}
		if strings.EqualFold(t.Name.Local, "title") {
			c.inTitle = true
		}
	case xml.EndElement:
		if strings.EqualFold(t.Name.Local, "title") {
			c.inTitle = false
		}
		if c.inside > 0 {
			c.end(strings.ToLower(t.Name.Local))
			if c.inside--; c.inside == 0 && c.main {
				c.b.flush()
				c.inside = -1
			}
		}
	case xml.CharData:
		if c.inTitle {
			c.title.Write(t)
		} else if c.inside > 0 {
			c.chars(string(t))
		}
	}
	return c.stop
}

func (c *htmlConv) run() doc.Run {
	r := doc.Run{}
	if c.bold > 0 {
		r.B = 1
	}
	if c.ital > 0 {
		r.I = 1
	}
	if c.code > 0 {
		r.C = 1
	}
	if n := len(c.links); n > 0 {
		r.A = c.links[n-1]
	}
	return r
}

func (c *htmlConv) chars(s string) {
	if c.pre == 0 {
		s = collapse(s)
	}
	c.b.text(s, c.run())
}

func headingLevel(tag string) int {
	if len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6' {
		return min(int(tag[1]-'0'), 3)
	}
	return 0
}

func (c *htmlConv) blockType() string {
	if c.quote > 0 {
		return "quote"
	}
	return "paragraph"
}

func (c *htmlConv) start(t xml.StartElement) {
	tag := strings.ToLower(t.Name.Local)
	if lv := headingLevel(tag); lv > 0 {
		c.b.start("heading", lv)
		return
	}
	switch tag {
	case "p", "div", "dt", "dd", "section", "article", "header", "footer", "main", "figure", "figcaption":
		if c.b.cur == nil || len(c.b.cur.Runs) > 0 || c.b.cell != nil {
			c.b.start(c.blockType(), 0)
		}
	case "ul", "ol":
		c.b.flush()
		c.lists = append(c.lists, map[string]string{"ul": "bullet", "ol": "number"}[tag])
	case "li":
		typ := "bullet"
		if n := len(c.lists); n > 0 {
			typ = c.lists[n-1]
		}
		c.b.start(typ, 0)
	case "pre":
		c.pre++
		c.b.start("code", 0)
	case "blockquote":
		c.quote++
		c.b.start("quote", 0)
	case "br":
		c.b.text("\n", c.run())
	case "hr":
		if c.b.cell == nil {
			c.b.add(doc.Block{Type: "divider"})
		}
	case "strong", "b":
		c.bold++
	case "em", "i":
		c.ital++
	case "code", "tt", "kbd", "samp":
		if c.pre == 0 {
			c.code++
		}
	case "a":
		c.links = append(c.links, refHref(c.dir, attr(t, "href")))
	case "img":
		c.image(attr(t, "src"), attr(t, "alt"))
	case "table":
		c.tableStart()
	case "tr":
		if c.tables == 1 {
			c.row = nil
		}
	case "td", "th":
		if c.tables == 1 {
			c.cellRuns = nil
			c.b.cell = &c.cellRuns
		} else {
			c.b.text(" ", doc.Run{})
		}
	}
}

func (c *htmlConv) end(tag string) {
	if headingLevel(tag) > 0 {
		c.b.flush()
		return
	}
	switch tag {
	case "p", "div", "li", "dt", "dd", "section", "article", "header", "footer", "main", "figure", "figcaption":
		c.b.flush()
	case "ul", "ol":
		c.b.flush()
		if n := len(c.lists); n > 0 {
			c.lists = c.lists[:n-1]
		}
	case "pre":
		c.pre = max(0, c.pre-1)
		c.b.flush()
	case "blockquote":
		c.quote = max(0, c.quote-1)
		c.b.flush()
	case "strong", "b":
		c.bold = max(0, c.bold-1)
	case "em", "i":
		c.ital = max(0, c.ital-1)
	case "code", "tt", "kbd", "samp":
		c.code = max(0, c.code-1)
	case "a":
		if n := len(c.links); n > 0 {
			c.links = c.links[:n-1]
		}
	case "td", "th":
		if c.tables == 1 && c.b.cell != nil {
			c.row = append(c.row, trimRuns(doc.Normalize(c.cellRuns)))
			c.b.cell = nil
		}
	case "tr":
		if c.tables == 1 && len(c.row) > 0 {
			c.rows = append(c.rows, c.row)
			c.row = nil
		}
	case "table":
		c.tableEnd()
	}
}

func (c *htmlConv) tableStart() {
	c.tables++
	if c.tables == 1 {
		c.b.flush()
		c.rows, c.row = nil, nil
	}
}

func (c *htmlConv) tableEnd() {
	if c.tables == 0 {
		return
	}
	if c.tables--; c.tables > 0 {
		return
	}
	c.b.cell = nil
	if len(c.row) > 0 {
		c.rows = append(c.rows, c.row)
	}
	if len(c.rows) > 0 {
		c.b.add(doc.Block{Type: "table", Rows: c.rows})
	}
	c.rows, c.row = nil, nil
}

func (c *htmlConv) image(src, alt string) {
	if c.b.cell != nil {
		c.b.skipped = append(c.b.skipped, Skipped{src, "ảnh trong bảng không được nhập"})
		return
	}
	switch {
	case strings.HasPrefix(src, "data:"):
		if live.ValidImageSrc(src) {
			c.b.add(doc.Block{Type: "image", Src: src, Alt: truncate(alt, 300)})
		} else {
			c.b.skipped = append(c.b.skipped, Skipped{"ảnh nhúng", "ảnh quá lớn hoặc định dạng không hỗ trợ"})
		}
		return
	case isWebHref(src):
		c.b.skipped = append(c.b.skipped, Skipped{src, "ảnh trên web không được tải về"})
		return
	}
	p, ok := archivePath(c.dir, src)
	if !ok {
		c.b.skipped = append(c.b.skipped, Skipped{src, "không tìm thấy ảnh"})
		return
	}
	blk, skip, err := imageBlock(c.a, p, alt, c.lim)
	switch {
	case err != nil:
		c.stop = err
	case skip != nil:
		c.b.skipped = append(c.b.skipped, *skip)
	default:
		c.b.add(blk)
	}
}
