package importer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"path"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const (
	docxType = "application/vnd.openxmlformats-officedocument.wordprocessingml.document"
	xlsxType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"

	textExpansion      = 100
	textExpansionFloor = 4 << 20
)

var textLimits = Limits{Entries: 2000, Total: 64 << 20, TextFile: 32 << 20, XMLDepth: 256, XMLElements: 2_000_000}

var errTextFull = errors.New("text is full")

// Text returns at most limit bytes of the words in a DOCX, XLSX or text file of the given content type.
func Text(ctx context.Context, contentType string, b []byte, limit int) (string, error) {
	switch contentType {
	case "text/plain", "text/csv", "text/markdown":
		return cutText(decodeText(b), limit), nil
	case docxType, xlsxType:
	default:
		return "", ErrFormat
	}
	lim := textLimits
	lim.Total = min(lim.Total, max(textExpansionFloor, int64(len(b))*textExpansion))
	a, err := openZip(b, lim)
	if err != nil {
		return "", err
	}
	w := &wordReader{ctx: ctx, a: a, lim: lim, limit: limit}
	read := w.docx
	if contentType == xlsxType {
		read = w.xlsx
	}
	if err := read(); err != nil && !errors.Is(err, errTextFull) {
		return "", err
	}
	return strings.ToValidUTF8(w.out.String(), ""), nil
}

func cutText(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

func decodeText(b []byte) string {
	var order binary.ByteOrder
	switch {
	case bytes.HasPrefix(b, []byte{0xff, 0xfe}):
		order = binary.LittleEndian
	case bytes.HasPrefix(b, []byte{0xfe, 0xff}):
		order = binary.BigEndian
	default:
		return strings.ToValidUTF8(string(bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))), "")
	}
	units := make([]uint16, len(b)/2-1)
	for i := range units {
		units[i] = order.Uint16(b[2*i+2:])
	}
	return string(utf16.Decode(units))
}

type wordReader struct {
	ctx   context.Context
	a     *archive
	lim   Limits
	limit int
	out   strings.Builder
}

func (w *wordReader) write(s string) error {
	if w.out.Len()+len(s) > w.limit {
		w.out.WriteString(s[:w.limit-w.out.Len()])
		return errTextFull
	}
	w.out.WriteString(s)
	return nil
}

func (w *wordReader) part(name string, fn func(xml.Token) error) error {
	return readXMLPart(w.a, name, w.lim, func(tok xml.Token) error {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		if _, ok := tok.(xml.Directive); ok {
			return errBadXML
		}
		return fn(tok)
	})
}

func (w *wordReader) parts(patterns ...string) []string {
	var out []string
	for _, p := range patterns {
		for _, name := range w.a.names() {
			if ok, _ := path.Match(p, name); ok {
				out = append(out, name)
			}
		}
	}
	return out
}

func (w *wordReader) docx() error {
	if !w.a.has("word/document.xml") {
		return ErrFormat
	}
	for _, name := range w.parts("word/document.xml", "word/header*.xml", "word/footer*.xml", "word/footnotes.xml", "word/endnotes.xml") {
		inText := false
		err := w.part(name, func(tok xml.Token) error {
			switch t := tok.(type) {
			case xml.StartElement:
				inText = t.Name.Local == "t"
				if t.Name.Local == "tab" || t.Name.Local == "br" || t.Name.Local == "cr" {
					return w.write(" ")
				}
			case xml.EndElement:
				inText = false
				if t.Name.Local == "p" {
					return w.write("\n")
				}
			case xml.CharData:
				if inText {
					return w.write(string(t))
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *wordReader) xlsx() error {
	if !w.a.has("xl/workbook.xml") {
		return ErrFormat
	}
	err := w.part("xl/workbook.xml", func(tok xml.Token) error {
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "sheet" {
			return w.write(attr(se, "name") + "\n")
		}
		return nil
	})
	if err != nil {
		return err
	}
	shared, err := w.sharedStrings()
	if err != nil {
		return err
	}
	for _, name := range w.parts("xl/worksheets/*.xml") {
		if err := w.sheet(name, shared); err != nil {
			return err
		}
	}
	return nil
}

func (w *wordReader) sharedStrings() ([]string, error) {
	var shared []string
	var cur strings.Builder
	inText, spoken := false, false
	err := w.part("xl/sharedStrings.xml", func(tok xml.Token) error {
		switch t := tok.(type) {
		case xml.StartElement:
			inText = t.Name.Local == "t" && !spoken
			spoken = spoken || t.Name.Local == "rPh"
		case xml.EndElement:
			inText = false
			switch t.Name.Local {
			case "rPh":
				spoken = false
			case "si":
				shared = append(shared, cur.String())
				cur.Reset()
			}
		case xml.CharData:
			if inText {
				cur.Write(t)
			}
		}
		return nil
	})
	return shared, err
}

func (w *wordReader) sheet(name string, shared []string) error {
	var value strings.Builder
	kind, inValue := "", false
	return w.part(name, func(tok xml.Token) error {
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "c" {
				kind = attr(t, "t")
				value.Reset()
			}
			inValue = t.Name.Local == "v" || t.Name.Local == "t"
		case xml.CharData:
			if inValue {
				value.Write(t)
			}
		case xml.EndElement:
			inValue = false
			switch t.Name.Local {
			case "c":
				return w.write(cellText(kind, value.String(), shared) + "\t")
			case "row":
				return w.write("\n")
			}
		}
		return nil
	})
}

func cellText(kind, value string, shared []string) string {
	if kind != "s" {
		return value
	}
	i, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || i < 0 || i >= len(shared) {
		return ""
	}
	return shared[i]
}
