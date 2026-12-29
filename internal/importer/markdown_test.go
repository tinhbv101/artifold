package importer

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/png"
	"strings"
	"testing"

	"teampages/internal/live/doc"
)

func tinyPNG(t *testing.T, side int) []byte {
	t.Helper()
	var buf bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7919 % 251)
	}
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMarkdownInlinesImagesAndMarksInternalLinks(t *testing.T) {
	small := tinyPNG(t, 4)
	lim := DefaultLimits
	lim.Image = 2 << 10
	a, err := openZip(makeZip(t,
		entry("notes/page.md", "# Tiêu đề\n\nXem ![sơ đồ](img/a.png) và [trang khác](other%20page.md#x), [web](https://example.com).\n\n![to](img/big.png)\n\n![mất](img/none.png)\n"),
		zipEntry{name: "notes/img/a.png", data: small},
		zipEntry{name: "notes/img/big.png", data: tinyPNG(t, 64)},
		entry("notes/other page.md", "x"),
	), lim)
	if err != nil {
		t.Fatal(err)
	}
	outs, err := convertMarkdown(a, "notes/page.md", lim)
	if err != nil || len(outs) != 1 {
		t.Fatalf("%v %d", err, len(outs))
	}
	o := outs[0]
	if o.title != "page" || o.kind != doc.Kind.Name {
		t.Fatalf("title %q kind %q", o.title, o.kind)
	}
	var img *doc.Block
	links := map[string]string{}
	for i, b := range o.blocks {
		if b.Type == "image" {
			img = &o.blocks[i]
		}
		for _, r := range b.Runs {
			if r.A != "" {
				links[r.T] = r.A
			}
		}
	}
	if img == nil || img.Src != "data:image/png;base64,"+base64.StdEncoding.EncodeToString(small) || img.Alt != "sơ đồ" {
		t.Fatalf("image block %+v", img)
	}
	if links["trang khác"] != refPrefix+"notes%2Fother%20page.md" || links["web"] != "https://example.com" {
		t.Fatalf("links %v", links)
	}
	reasons := ""
	for _, s := range o.skipped {
		reasons += s.Name + ":" + s.Reason + ";"
	}
	if !strings.Contains(reasons, "notes/img/big.png:") || !strings.Contains(reasons, "notes/img/none.png:") {
		t.Fatalf("skipped %q", reasons)
	}
}

func TestNotionNamesLoseTheirIDs(t *testing.T) {
	tests := map[string]string{
		"Kế hoạch 0123456789abcdef0123456789abcdef.md":  "Kế hoạch",
		"Bảng 0123456789abcdef0123456789abcdef_all.csv": "Bảng",
		"plain.markdown": "plain",
		"  .md":          "Không tên",
	}
	for in, want := range tests {
		if got := titleOf(in); got != want {
			t.Errorf("titleOf(%q) = %q, want %q", in, got, want)
		}
	}
	if got := folderOf("Export 0123456789abcdef0123456789abcdef/Sub 0123456789abcdef0123456789abcdef/a.md"); strings.Join(got, "|") != "Export|Sub" {
		t.Fatalf("folder %v", got)
	}
}

func TestCSVBecomesSheetSeedWithoutFormulas(t *testing.T) {
	a := single("Việc 0123456789abcdef0123456789abcdef.csv", []byte("Tên,Số,Ghi chú\nAn,12,=HYPERLINK(\"x\")\nBình,3.5,'trích\n"), DefaultLimits)
	outs, err := convertCSV(a, "Việc 0123456789abcdef0123456789abcdef.csv", DefaultLimits)
	if err != nil || len(outs) != 1 {
		t.Fatal(err)
	}
	seed := string(outs[0].seed)
	for _, want := range []string{`"Việc"`, `"Tên"`, `"'=HYPERLINK(\"x\")"`, `"''trích"`, `"An",12,`} {
		if !strings.Contains(seed, want) {
			t.Errorf("seed %s lacks %s", seed, want)
		}
	}
	if outs[0].kind != "sheet" || outs[0].title != "Việc" {
		t.Fatalf("%+v", outs[0])
	}
}
