package importer

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"strings"

	"teampages/internal/xmlguard"
)

var (
	errXMLLimit = errors.New("tệp XML/HTML lồng quá sâu hoặc quá nhiều phần tử")
	errBadXML   = errors.New("tệp XML/HTML hỏng")
)

func passCharset(_ string, in io.Reader) (io.Reader, error) { return in, nil }

func scanXML(r io.Reader, html bool, lim Limits, fn func(xml.Token) error) error {
	src := xmlguard.NewReader(r)
	d := xml.NewDecoder(src)
	d.CharsetReader = passCharset
	if html {
		d.Strict, d.AutoClose, d.Entity = false, xml.HTMLAutoClose, xml.HTMLEntity
	}
	depth, n := 0, 0
	for {
		src.NextToken()
		tok, err := d.Token()
		if err == io.EOF {
			return nil
		}
		if errors.Is(err, xmlguard.ErrTag) {
			return errXMLLimit
		}
		if err != nil {
			return fmt.Errorf("%w: %v", errBadXML, err)
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
			n++
			if depth > lim.XMLDepth || n > lim.XMLElements {
				return errXMLLimit
			}
		case xml.EndElement:
			depth--
		}
		if err := fn(tok); err != nil {
			return err
		}
	}
}

func attr(se xml.StartElement, local string) string {
	for _, a := range se.Attr {
		if strings.EqualFold(a.Name.Local, local) {
			return a.Value
		}
	}
	return ""
}

func hasAttr(se xml.StartElement, local string) bool {
	for _, a := range se.Attr {
		if strings.EqualFold(a.Name.Local, local) {
			return true
		}
	}
	return false
}
