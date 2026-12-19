package importer

import (
	"strings"
	"testing"

	"teampages/internal/live/doc"
)

const wNS = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:a="http://schemas.openxmlformats.org/drawingml/2006/main" xmlns:wp="http://schemas.openxmlformats.org/drawingml/2006/wordprocessingDrawing"`

func docxFixture(t *testing.T) []byte {
	t.Helper()
	body := `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<w:document ` + wNS + `><w:body>
<w:p><w:pPr><w:pStyle w:val="Tieude1"/></w:pPr><w:r><w:t>Báo cáo</w:t></w:r></w:p>
<w:p><w:pPr><w:pStyle w:val="Heading2"/></w:pPr><w:r><w:t>Phần</w:t></w:r></w:p>
<w:p><w:r><w:t xml:space="preserve">Chữ </w:t></w:r><w:r><w:rPr><w:b/></w:rPr><w:t>đậm</w:t></w:r><w:r><w:rPr><w:i w:val="1"/><w:b w:val="0"/></w:rPr><w:t xml:space="preserve"> nghiêng</w:t></w:r>
<w:hyperlink r:id="rIdLink"><w:r><w:t> liên kết</w:t></w:r></w:hyperlink></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr><w:r><w:t>chấm</w:t></w:r></w:p>
<w:p><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="2"/></w:numPr></w:pPr><w:r><w:t>số</w:t></w:r></w:p>
<w:tbl><w:tr><w:tc><w:p><w:r><w:t>A</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>B</w:t></w:r></w:p></w:tc></w:tr>
<w:tr><w:tc><w:p><w:r><w:t>1</w:t></w:r></w:p></w:tc><w:tc><w:p><w:r><w:t>2</w:t></w:r></w:p></w:tc></w:tr></w:tbl>
<w:p><w:r><w:drawing><wp:inline><wp:docPr id="1" name="Hình" descr="ảnh mô tả"/><a:graphic><a:graphicData><a:blip r:embed="rIdImg"/></a:graphicData></a:graphic></wp:inline></w:drawing></w:r></w:p>
<w:p><w:r><w:drawing><a:blip r:embed="rIdEmf"/></w:drawing></w:r></w:p>
</w:body></w:document>`
	styles := `<w:styles ` + wNS + `><w:style w:styleId="Tieude1"><w:name w:val="heading 1"/></w:style><w:style w:styleId="Heading2"><w:name w:val="heading 2"/></w:style></w:styles>`
	numbering := `<w:numbering ` + wNS + `>
<w:abstractNum w:abstractNumId="10"><w:lvl w:ilvl="0"><w:numFmt w:val="bullet"/></w:lvl></w:abstractNum>
<w:abstractNum w:abstractNumId="11"><w:lvl w:ilvl="0"><w:numFmt w:val="decimal"/></w:lvl></w:abstractNum>
<w:num w:numId="1"><w:abstractNumId w:val="10"/></w:num><w:num w:numId="2"><w:abstractNumId w:val="11"/></w:num></w:numbering>`
	rels := `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
<Relationship Id="rIdLink" Type="hyperlink" Target="https://example.com/a" TargetMode="External"/>
<Relationship Id="rIdImg" Type="image" Target="media/image1.png"/>
<Relationship Id="rIdEmf" Type="image" Target="media/image2.emf"/></Relationships>`
	return makeZip(t, entry("word/document.xml", body), entry("word/styles.xml", styles), entry("word/numbering.xml", numbering),
		entry("word/_rels/document.xml.rels", rels), zipEntry{name: "word/media/image1.png", data: tinyPNG(t, 3)}, entry("word/media/image2.emf", "x"))
}

func TestDocxToBlocks(t *testing.T) {
	a, err := openZip(docxFixture(t), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	outs, err := convertDocx(a, "Báo cáo quý.docx", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	o := outs[0]
	if o.title != "Báo cáo quý" {
		t.Fatalf("title %q", o.title)
	}
	var types []string
	for _, b := range o.blocks {
		types = append(types, b.Type)
	}
	if got := strings.Join(types, " "); got != "heading heading paragraph bullet number table image" {
		t.Fatalf("types %s", got)
	}
	md := doc.ToMarkdown(o.blocks)
	for _, s := range []string{"# Báo cáo", "## Phần", "- chấm", "1. số", "| A | B |", "| 1 | 2 |", "![ảnh mô tả](data:image/png;base64,"} {
		if !strings.Contains(md, s) {
			t.Errorf("markdown lacks %q:\n%s", s, md)
		}
	}
	runs := o.blocks[2].Runs
	if len(runs) != 4 || runs[1] != (doc.Run{T: "đậm", B: 1}) || runs[2] != (doc.Run{T: " nghiêng", I: 1}) || runs[3] != (doc.Run{T: " liên kết", A: "https://example.com/a"}) {
		t.Fatalf("runs %+v", runs)
	}
	if len(o.skipped) != 1 || !strings.Contains(o.skipped[0].Name, "image2.emf") {
		t.Fatalf("skipped %+v", o.skipped)
	}
}
