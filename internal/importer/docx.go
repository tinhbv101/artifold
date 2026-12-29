package importer

import (
	"bytes"
	"encoding/xml"
	"errors"
	"regexp"
	"strings"

	"teampages/internal/live/doc"
)

var headingNameRe = regexp.MustCompile(`(?i)^heading\s?([1-9])$`)

type docxRel struct {
	target   string
	external bool
}

// docxPara is a paragraph being read; one in a text box starts while the one around it is still open.
type docxPara struct {
	inRun, inT, bold, ital bool
	style, numID, ilvl     string
	link, alt              string
	runs                   []doc.Run
	images                 []doc.Block
}

type docxConv struct {
	docxPara
	around []docxPara

	a       *archive
	lim     Limits
	b       builder
	levels  map[string]int
	bullets map[string]map[string]bool
	rels    map[string]docxRel

	found    int
	copies   []int
	skipping int
	tables   int
	rows     [][][]doc.Run
	row      [][]doc.Run
	cell     []doc.Run
	stop     error
}

func onOff(se xml.StartElement) bool {
	v := strings.ToLower(attr(se, "val"))
	return v != "0" && v != "false" && v != "off" && v != "none"
}

func readXMLPart(a *archive, name string, lim Limits, fn func(xml.Token) error) error {
	b, err := a.read(name, lim.TextFile)
	if errors.Is(err, errMissing) {
		return nil
	}
	if err != nil {
		return err
	}
	return scanXML(bytes.NewReader(b), false, lim, fn)
}

func docxStyles(a *archive, lim Limits) (map[string]int, error) {
	out := map[string]int{}
	id := ""
	err := readXMLPart(a, "word/styles.xml", lim, func(tok xml.Token) error {
		se, ok := tok.(xml.StartElement)
		switch {
		case !ok:
		case se.Name.Local == "style":
			id = attr(se, "styleId")
		case se.Name.Local == "name" && id != "":
			name := strings.ToLower(attr(se, "val"))
			if m := headingNameRe.FindStringSubmatch(name); m != nil {
				out[id] = min(int(m[1][0]-'0'), 3)
			} else if name == "title" {
				out[id] = 1
			}
		}
		return nil
	})
	return out, err
}

func docxNumbering(a *archive, lim Limits) (map[string]map[string]bool, error) {
	abstract := map[string]map[string]bool{}
	nums := map[string]string{}
	abs, lvl, num := "", "", ""
	err := readXMLPart(a, "word/numbering.xml", lim, func(tok xml.Token) error {
		se, ok := tok.(xml.StartElement)
		if !ok {
			return nil
		}
		switch se.Name.Local {
		case "abstractNum":
			abs, num = attr(se, "abstractNumId"), ""
			abstract[abs] = map[string]bool{}
		case "lvl":
			lvl = attr(se, "ilvl")
		case "numFmt":
			if m := abstract[abs]; m != nil && num == "" {
				m[lvl] = attr(se, "val") == "bullet"
			}
		case "num":
			num = attr(se, "numId")
		case "abstractNumId":
			if num != "" {
				nums[num] = attr(se, "val")
			}
		}
		return nil
	})
	out := map[string]map[string]bool{}
	for n, a := range nums {
		out[n] = abstract[a]
	}
	return out, err
}

func docxRels(a *archive, lim Limits) (map[string]docxRel, error) {
	out := map[string]docxRel{}
	err := readXMLPart(a, "word/_rels/document.xml.rels", lim, func(tok xml.Token) error {
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "Relationship" {
			out[attr(se, "Id")] = docxRel{attr(se, "Target"), strings.EqualFold(attr(se, "TargetMode"), "External")}
		}
		return nil
	})
	return out, err
}

func convertDocx(a *archive, name string, lim Limits) ([]output, error) {
	if !a.has("word/document.xml") {
		return nil, ErrFormat
	}
	c := &docxConv{a: a, lim: lim}
	var err error
	if c.levels, err = docxStyles(a, lim); err != nil {
		return nil, err
	}
	if c.bullets, err = docxNumbering(a, lim); err != nil {
		return nil, err
	}
	if c.rels, err = docxRels(a, lim); err != nil {
		return nil, err
	}
	if err := readXMLPart(a, "word/document.xml", lim, c.token); err != nil {
		return nil, err
	}
	c.b.flush()
	blocks, skipped := fitBlocks(name, c.b.out)
	return []output{{title: titleOf(name), kind: doc.Kind.Name, blocks: blocks, skipped: append(c.b.skipped, skipped...)}}, nil
}

func (c *docxConv) token(tok xml.Token) error {
	if c.inFallback(tok) {
		return nil
	}
	switch t := tok.(type) {
	case xml.StartElement:
		c.start(t)
	case xml.EndElement:
		c.end(t.Name.Local)
	case xml.CharData:
		if c.inT {
			r := doc.Run{T: string(t), A: c.link}
			if c.bold {
				r.B = 1
			}
			if c.ital {
				r.I = 1
			}
			c.runs = append(c.runs, r)
			c.found++
		}
	}
	return c.stop
}

// inFallback skips the second copy of a drawing that Word keeps for older readers, unless the first gave nothing.
func (c *docxConv) inFallback(tok xml.Token) bool {
	last := len(c.copies) - 1
	switch t := tok.(type) {
	case xml.StartElement:
		switch {
		case c.skipping > 0, t.Name.Local == "Fallback" && last >= 0 && c.found > c.copies[last]:
			c.skipping++
		case t.Name.Local == "AlternateContent":
			c.copies = append(c.copies, c.found)
		}
	case xml.EndElement:
		if c.skipping > 0 {
			c.skipping--
			return true
		}
		if t.Name.Local == "AlternateContent" && last >= 0 {
			c.copies = c.copies[:last]
		}
	}
	return c.skipping > 0
}

func (c *docxConv) start(se xml.StartElement) {
	switch se.Name.Local {
	case "p":
		c.around = append(c.around, c.docxPara)
		c.docxPara = docxPara{ilvl: "0"}
	case "pStyle":
		c.style = attr(se, "val")
	case "numId":
		c.numID = attr(se, "val")
	case "ilvl":
		c.ilvl = attr(se, "val")
	case "r":
		c.inRun, c.bold, c.ital = true, false, false
	case "b":
		if c.inRun {
			c.bold = onOff(se)
		}
	case "i":
		if c.inRun {
			c.ital = onOff(se)
		}
	case "t":
		c.inT = c.inRun
	case "tab":
		if c.inRun {
			c.runs = append(c.runs, doc.Run{T: "\t"})
		}
	case "br", "cr":
		if c.inRun {
			c.runs = append(c.runs, doc.Run{T: "\n"})
		}
	case "hyperlink":
		if r, ok := c.rels[attr(se, "id")]; ok && r.external && doc.ValidHref(r.target) {
			c.link = r.target
		}
	case "docPr":
		c.alt = attr(se, "descr")
		if c.alt == "" {
			c.alt = attr(se, "title")
		}
	case "blip":
		c.image(attr(se, "embed"))
	case "tbl":
		if c.tables++; c.tables == 1 {
			c.b.flush()
			c.rows = nil
		}
	case "tr":
		if c.tables == 1 {
			c.row = nil
		}
	case "tc":
		if c.tables == 1 {
			c.cell = nil
		}
	}
}

func (c *docxConv) end(local string) {
	switch local {
	case "r":
		c.inRun, c.inT = false, false
	case "t":
		c.inT = false
	case "hyperlink":
		c.link = ""
	case "p":
		c.paragraph()
		if n := len(c.around) - 1; n >= 0 {
			c.docxPara, c.around = c.around[n], c.around[:n]
		}
	case "tc":
		if c.tables == 1 {
			c.row = append(c.row, trimRuns(doc.Normalize(c.cell)))
		}
	case "tr":
		if c.tables == 1 && len(c.row) > 0 {
			c.rows = append(c.rows, c.row)
		}
	case "tbl":
		if c.tables--; c.tables == 0 && len(c.rows) > 0 {
			c.b.add(doc.Block{Type: "table", Rows: c.rows})
			c.rows = nil
		}
	}
}

func (c *docxConv) paragraph() {
	if c.tables > 0 {
		if len(c.cell) > 0 && len(c.runs) > 0 {
			c.cell = append(c.cell, doc.Run{T: " "})
		}
		c.cell = append(c.cell, c.runs...)
		return
	}
	typ, level := "paragraph", 0
	if lv, ok := c.levels[c.style]; ok {
		typ, level = "heading", lv
	} else if m := headingNameRe.FindStringSubmatch(c.style); m != nil {
		typ, level = "heading", min(int(m[1][0]-'0'), 3)
	} else if lv, ok := c.bullets[c.numID]; ok && c.numID != "0" {
		typ = "number"
		if lv[c.ilvl] {
			typ = "bullet"
		}
	}
	c.b.start(typ, level)
	for _, r := range c.runs {
		c.b.text(r.T, r)
	}
	c.b.flush()
	for _, img := range c.images {
		c.b.add(img)
	}
}

func (c *docxConv) image(id string) {
	c.found++
	r, ok := c.rels[id]
	alt := c.alt
	c.alt = ""
	if !ok || r.external {
		c.b.skipped = append(c.b.skipped, Skipped{"ảnh " + id, "ảnh liên kết ngoài không được tải về"})
		return
	}
	dir, target := "word", r.target
	if strings.HasPrefix(target, "/") {
		dir, target = "", strings.TrimPrefix(target, "/")
	}
	p, ok := archivePath(dir, target)
	if !ok {
		c.b.skipped = append(c.b.skipped, Skipped{r.target, "không tìm thấy ảnh"})
		return
	}
	if c.tables > 0 {
		c.b.skipped = append(c.b.skipped, Skipped{p, "ảnh trong bảng không được nhập"})
		return
	}
	blk, skip, err := imageBlock(c.a, p, alt, c.lim)
	switch {
	case err != nil:
		c.stop = err
	case skip != nil:
		c.b.skipped = append(c.b.skipped, *skip)
	default:
		c.images = append(c.images, blk)
	}
}
