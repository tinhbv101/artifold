package xmlguard

import (
	"encoding/xml"
	"errors"
	"io"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
)

func readAll(d *xml.Decoder, before func()) (toks []xml.Token, err error) {
	for {
		before()
		tok, err := d.Token()
		if err != nil {
			return toks, err
		}
		toks = append(toks, xml.CopyToken(tok))
	}
}

func TestOnlyTagsAreLimited(t *testing.T) {
	long := strings.Repeat("a=b ", maxTagBytes)
	for name, c := range map[string]struct {
		in      string
		refused bool
	}{
		"text":                    {"<a>" + long + "</a>", false},
		"comment":                 {"<a>x<!-- <a \"" + long + "--></a>", false},
		"cdata":                   {"<a>x<![CDATA[<a \"" + long + "]]></a>", false},
		"instruction":             {"<?x <a \"" + long + "?><a/>", false},
		"one long value":          {`<a b="` + long + `>'"/>`, false},
		"many tags":               {"<r>" + strings.Repeat(`<a b="c"/>`, maxTagBytes) + "</r>", false},
		"many attributes":         {"<a" + strings.Repeat(` b=""`, maxTagBytes) + "/>", true},
		"after text":              {"<r>x<a" + strings.Repeat(` b=''`, maxTagBytes) + "/></r>", true},
		"after a comment":         {"<r><!-- \" --><a" + strings.Repeat(` b=">"`, maxTagBytes) + "/></r>", true},
		"after a declaration":     {"<!DOCTYPE a '><a'><a" + strings.Repeat(` b=""`, maxTagBytes) + "/>", true},
		"after a self-closed tag": {"<r><a/><a" + strings.Repeat(` b=""`, maxTagBytes) + "/></r>", true},
	} {
		src := NewReader(strings.NewReader(c.in))
		_, direct := readAll(xml.NewDecoder(src), src.NextToken)
		_, wrapped := readAll(NewDecoder(strings.NewReader(c.in)), func() {})
		for way, err := range map[string]error{"reader": direct, "decoder": wrapped} {
			if errors.Is(err, ErrTag) != c.refused || !c.refused && err != io.EOF {
				t.Errorf("%s, %s: %v", name, way, err)
			}
		}
	}
}

func TestDepthIsLimited(t *testing.T) {
	nested := func(n int) string { return "<r>" + strings.Repeat("<a><b/>", n) + strings.Repeat("</a>", n) + "</r>" }
	if _, err := readAll(NewDecoder(strings.NewReader(nested(maxDepth-2))), func() {}); err != io.EOF {
		t.Errorf("at the limit: %v", err)
	}
	if _, err := readAll(NewDecoder(strings.NewReader(nested(maxDepth-1))), func() {}); !errors.Is(err, ErrDepth) {
		t.Errorf("past the limit: %v", err)
	}
}

func TestTokensAreThoseOfThePlainDecoder(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	bits := []string{"<a", "<b:c", "</a>", "</b:c>", ">", "/>", ` x="1"`, ` b:y='<"'`, ` xmlns:b="u"`, " z", "text", "&lt;", "&bad;", "<!-- <a \" -->",
		"<![CDATA[<a ']]>", "<?p '?>", "<!D [<!E \">\">]>", "\"", "<br>", "é", "=", "<"}
	for range 20_000 {
		var sb strings.Builder
		sb.WriteString("<a>")
		for range rnd.IntN(12) {
			sb.WriteString(bits[rnd.IntN(len(bits))])
		}
		in := sb.String()
		want, wantErr := readAll(xml.NewDecoder(strings.NewReader(in)), func() {})
		got, err := readAll(NewDecoder(strings.NewReader(in)), func() {})
		if !reflect.DeepEqual(got, want) || (err == io.EOF) != (wantErr == io.EOF) {
			t.Fatalf("%q: %v %v, want %v %v", in, got, err, want, wantErr)
		}
		for _, html := range []bool{false, true} {
			src := NewReader(strings.NewReader(in))
			guarded, plain := xml.NewDecoder(src), xml.NewDecoder(strings.NewReader(in))
			if html {
				guarded.Strict, guarded.AutoClose, plain.Strict, plain.AutoClose = false, xml.HTMLAutoClose, false, xml.HTMLAutoClose
			}
			want, wantErr := readAll(plain, func() {})
			tags := 0
			got, err := readAll(guarded, func() {
				if src.at == inTag {
					tags++
				}
				src.NextToken()
			})
			if !reflect.DeepEqual(got, want) || (err == nil) != (wantErr == nil) {
				t.Fatalf("%q html %v: %v %v, want %v %v", in, html, got, err, want, wantErr)
			}
			starts := 0
			for _, tok := range got {
				if _, ok := tok.(xml.StartElement); ok {
					starts++
				}
			}
			if tags < starts {
				t.Fatalf("%q html %v: %d tags seen for %d start tags", in, html, tags, starts)
			}
		}
	}
}
