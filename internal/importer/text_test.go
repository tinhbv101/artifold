package importer

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func textOf(t *testing.T, contentType string, b []byte) string {
	t.Helper()
	text, err := Text(context.Background(), contentType, b, 1000)
	if err != nil {
		t.Fatal(err)
	}
	return text
}

func TestTextOfPlainFiles(t *testing.T) {
	for in, want := range map[string]string{
		"Biên bản":                           "Biên bản",
		"\xef\xbb\xbfBiên bản":               "Biên bản",
		"\xff\xfeB\x00i\x00\xea\x00n\x00":    "Biên",
		"\xfe\xff\x00B\x00i\x00\xea\x00n":    "Biên",
		"a\xffb":                             "ab",
		strings.Repeat("a", 999) + "ê" + "z": strings.Repeat("a", 999),
	} {
		if got := textOf(t, "text/plain", []byte(in)); got != want {
			t.Errorf("%.20q = %.40q, want %.40q", in, got, want)
		}
	}
	for _, ct := range []string{"text/csv", "text/markdown"} {
		if got := textOf(t, ct, []byte("# Một,hai")); got != "# Một,hai" {
			t.Errorf("%s = %q", ct, got)
		}
	}
	if _, err := Text(context.Background(), "image/png", []byte("x"), 10); !errors.Is(err, ErrFormat) {
		t.Errorf("image: %v", err)
	}
}

func TestTextOfDocx(t *testing.T) {
	b := makeZip(t,
		entry("word/document.xml", `<w:document xmlns:w="w"><w:body><w:p><w:r><w:t>Hợp đồ</w:t></w:r><w:r><w:t>ng</w:t><w:tab/><w:t>số 42</w:t></w:r></w:p>
			<w:p><w:r><w:t>Điều khoản</w:t><w:br/><w:t>mới</w:t></w:r><w:r><w:delText>đã xoá</w:delText><w:instrText>PAGE</w:instrText></w:r></w:p></w:body></w:document>`),
		entry("word/header1.xml", `<w:hdr xmlns:w="w"><w:p><w:r><w:t>Đầu trang</w:t></w:r></w:p></w:hdr>`),
		entry("word/footnotes.xml", `<w:footnotes xmlns:w="w"><w:p><w:r><w:t>Chú thích</w:t></w:r></w:p></w:footnotes>`),
		entry("word/comments.xml", `<w:comments xmlns:w="w"><w:p><w:r><w:t>lời bàn</w:t></w:r></w:p></w:comments>`))
	got := textOf(t, docxType, b)
	for _, want := range []string{"Hợp đồng số 42", "Điều khoản mới", "Đầu trang", "Chú thích"} {
		if !strings.Contains(strings.Join(strings.Fields(got), " "), want) {
			t.Errorf("%q not in %q", want, got)
		}
	}
	for _, no := range []string{"đã xoá", "PAGE", "lời bàn"} {
		if strings.Contains(got, no) {
			t.Errorf("%q in %q", no, got)
		}
	}
}

func TestTextOfXlsx(t *testing.T) {
	b := makeZip(t,
		entry("xl/workbook.xml", `<workbook><sheets><sheet name="Ngân sách" sheetId="1"/></sheets></workbook>`),
		entry("xl/sharedStrings.xml", `<sst><si><t>Tiền thuê</t></si><si><r><t>Tiền </t></r><r><t>điện</t></r><rPh><t>phiên âm</t></rPh></si></sst>`),
		entry("xl/worksheets/sheet1.xml", `<worksheet><sheetData><row><c t="s"><v>1</v></c><c><f>SUM(A1)</f><v>1250</v></c></row><row><c t="inlineStr"><is><t>Ghi chú</t></is></c><c t="s"><v>99</v></c></row></sheetData></worksheet>`))
	got := strings.Join(strings.Fields(textOf(t, xlsxType, b)), " ")
	if got != "Ngân sách Tiền điện 1250 Ghi chú" {
		t.Errorf("got %q", got)
	}
}

func TestTextRefusesHostileFiles(t *testing.T) {
	word := func(xml string) []byte { return makeZip(t, entry("word/document.xml", xml)) }
	many := make([]zipEntry, 2001)
	for i := range many {
		many[i] = entry("word/"+strings.Repeat("a", i%200+1)+string(rune('a'+i%26)), "")
	}
	for name, b := range map[string][]byte{
		"not a zip":       []byte("PK nothing"),
		"no document":     makeZip(t, entry("word/other.xml", "<a/>")),
		"broken xml":      word(`<w:p><w:t>a`),
		"external entity": word(`<!DOCTYPE a [<!ENTITY x SYSTEM "file:///etc/passwd">]><w:p><w:t>&x;</w:t></w:p>`),
		"doctype":         word(`<!DOCTYPE a><w:p><w:t>a</w:t></w:p>`),
		"deep":            word(strings.Repeat("<a>", 300) + strings.Repeat("</a>", 300)),
		"bomb":            word(`<w:p><w:t>` + strings.Repeat(" ", 40<<20) + `</w:t></w:p>`),
		"entries":         makeZip(t, many...),
		"traversal":       makeZip(t, entry("../word/document.xml", "<a/>")),
	} {
		if text, err := Text(context.Background(), docxType, b, 1000); err == nil {
			t.Errorf("%s read as %.40q", name, text)
		}
	}
}

func TestTextIsCappedAndStops(t *testing.T) {
	long := makeZip(t, entry("word/document.xml", `<w:p>`+strings.Repeat(`<w:t>điều </w:t>`, 5000)+`</w:p>`))
	for limit := 990; limit < 1000; limit++ {
		if got, err := Text(context.Background(), docxType, long, limit); err != nil || len(got) > limit || len(got) < 900 || !utf8.ValidString(got) {
			t.Errorf("limit %d: %d bytes, valid %v, %v", limit, len(got), utf8.ValidString(got), err)
		}
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := Text(ctx, docxType, long, 1000); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("past the deadline: %v", err)
	}
}

func TestHugeTagsAreRefusedBeforeDecoding(t *testing.T) {
	tag := `<w:p` + strings.Repeat(` a=""`, 600_000) + `/>`
	docx := func(xml string) []byte { return makeZip(t, entry("word/document.xml", xml)) }
	for name, read := range map[string]func() error{
		"docx text": func() error { _, err := Text(context.Background(), docxType, docx(tag), 1000); return err },
		"xlsx text": func() error {
			_, err := Text(context.Background(), xlsxType, makeZip(t, entry("xl/workbook.xml", `<workbook/>`),
				entry("xl/sharedStrings.xml", tag), entry("xl/worksheets/sheet1.xml", tag)), 1000)
			return err
		},
		"docx import": func() error {
			a, err := openZip(docx(tag), DefaultLimits)
			if err != nil {
				t.Fatal(err)
			}
			_, err = convertDocx(a, "a.docx", DefaultLimits)
			return err
		},
		"html import": func() error {
			_, err := convertHTML(single("a.html", []byte(`<p`+strings.Repeat(" a", 1_000_000)+`>x</p>`), DefaultLimits), "a.html", DefaultLimits)
			return err
		},
		"drawio import": func() error {
			_, err := convertDrawio(single("a.drawio", []byte(tag), DefaultLimits), "a.drawio", DefaultLimits)
			return err
		},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		err := read()
		runtime.ReadMemStats(&after)
		if !errors.Is(err, errXMLLimit) {
			t.Errorf("%s: %v", name, err)
		}
		if mb := (after.TotalAlloc - before.TotalAlloc) >> 20; mb > 120 {
			t.Errorf("%s took %d MB", name, mb)
		}
	}
}

func TestLargeOrdinaryPartsAreRead(t *testing.T) {
	image := strings.Repeat("iVBORw0KGgo=\n>", 200_000)
	spaces := ""
	for i := range 60 {
		spaces += fmt.Sprintf(` xmlns:n%d="http://schemas.example.com/office/word/%d/main"`, i, i)
	}
	body := `<w:document xmlns:w="w"` + spaces + `><!-- ` + strings.Repeat(`<a b=c `, 20_000) + `--><w:p><v:shape gfxdata="` + image + `"/><w:r><w:t><![CDATA[` +
		strings.Repeat(`<a b="c `, 20_000) + `]]>chữ</w:t></w:r></w:p></w:document>`
	text, err := Text(context.Background(), docxType, makeZip(t, entry("word/document.xml", body)), 1<<20)
	if err != nil || !strings.Contains(text, "chữ") {
		t.Errorf("%d bytes, %v", len(text), err)
	}
}
