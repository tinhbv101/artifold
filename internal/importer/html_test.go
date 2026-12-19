package importer

import (
	"errors"
	"strings"
	"testing"

	"teampages/internal/live/doc"
)

const confluencePage = `<!DOCTYPE html>
<html><head><title>Không gian : Quy trình &amp; mẫu</title>
<script>if (a < b && c) { x(); }</script><style>p{color:red}</style></head>
<body><div id="breadcrumbs">Trang chủ</div>
<div id="main-content" class="wiki-content group">
<h1>Mở đầu</h1>
<p>Chữ <strong>đậm</strong> và <em>nghiêng</em>&nbsp;với <a href="Other-Page_123.html">trang khác</a> và <code>mã</code><br>dòng hai
<h4>Nhỏ</h4>
<ul><li>một<li>hai</ul>
<ol><li>đầu</li></ol>
<pre>a  b
c</pre>
<blockquote><p>trích</p></blockquote>
<hr>
<table><tr><th>A</th><th>B</th></tr><tr><td><p>1</p><p>2</p></td><td>x</td></tr></table>
<p><img src="attachments/1/a.png" alt="hình"></p>
<input checked disabled>
</div>
<div id="footer">Tạo bởi ai đó</div>
</body></html>`

func TestConfluenceHTMLToBlocks(t *testing.T) {
	a, err := openZip(makeZip(t, entry("SPACE/Quy-trinh_1.html", confluencePage), zipEntry{name: "SPACE/attachments/1/a.png", data: tinyPNG(t, 2)}), DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	outs, err := convertHTML(a, "SPACE/Quy-trinh_1.html", DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	o := outs[0]
	if o.title != "Quy trình & mẫu" {
		t.Fatalf("title %q", o.title)
	}
	var types []string
	for _, b := range o.blocks {
		types = append(types, b.Type)
	}
	want := "heading paragraph heading bullet bullet number code quote divider table image"
	if strings.Join(types, " ") != want {
		t.Fatalf("types\n got %s\nwant %s", strings.Join(types, " "), want)
	}
	md := doc.ToMarkdown(o.blocks)
	for _, s := range []string{"# Mở đầu", "**đậm**", "*nghiêng*", "[trang khác](" + refPrefix + "SPACE%2FOther-Page_123.html)", "`mã`", "### Nhỏ", "a  b\nc", "> trích", "| A | B |", "| 1 2 | x |"} {
		if !strings.Contains(md, s) {
			t.Errorf("markdown lacks %q:\n%s", s, md)
		}
	}
	if strings.Contains(md, "Trang chủ") || strings.Contains(md, "Tạo bởi") || strings.Contains(md, "color") {
		t.Errorf("chrome outside main-content leaked:\n%s", md)
	}
	if o.blocks[len(o.blocks)-1].Alt != "hình" {
		t.Errorf("image %+v", o.blocks[len(o.blocks)-1])
	}
}

func TestDeepXMLIsRefused(t *testing.T) {
	lim := DefaultLimits
	lim.XMLDepth = 50
	deep := strings.Repeat("<div>", 100) + "x" + strings.Repeat("</div>", 100)
	a := single("deep.html", []byte("<html><body>"+deep+"</body></html>"), lim)
	if _, err := convertHTML(a, "deep.html", lim); !errors.Is(err, errXMLLimit) {
		t.Fatalf("got %v", err)
	}
	lim = DefaultLimits
	lim.XMLElements = 30
	many := strings.Repeat("<p>x</p>", 40)
	a = single("many.html", []byte(many), lim)
	if _, err := convertHTML(a, "many.html", lim); !errors.Is(err, errXMLLimit) {
		t.Fatalf("got %v", err)
	}
}
