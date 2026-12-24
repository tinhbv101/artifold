// Package xmlguard stops an XML decoder before a hostile file fills the memory: encoding/xml collects all attributes of
// a tag before it returns the tag, and remembers every open tag.
package xmlguard

import (
	"bufio"
	"encoding/xml"
	"errors"
	"io"
)

const (
	maxTagBytes = 16 << 10
	maxDepth    = 256
)

var (
	// ErrTag means a tag holds more than maxTagBytes outside its quoted values.
	ErrTag = errors.New("xml: tag has too many attributes")
	// ErrDepth means tags are nested more than maxDepth deep.
	ErrDepth = errors.New("xml: nested too deep")
)

type place int

const (
	between place = iota
	opened
	inTag
	other
)

// Reader feeds one xml.Decoder byte by byte. NextToken must be called before each token is asked for.
type Reader struct {
	r     *bufio.Reader
	at    place
	last  byte
	quote byte
	n     int
}

func NewReader(r io.Reader) *Reader { return &Reader{r: bufio.NewReader(r)} }

// NextToken starts the count again. The decoder has already taken the "<" that ended a text.
func (r *Reader) NextToken() {
	r.at, r.quote, r.n = between, 0, 0
	if r.last == '<' {
		r.at = opened
	}
}

func (r *Reader) ReadByte() (byte, error) {
	b, err := r.r.ReadByte()
	if err != nil {
		return 0, err
	}
	r.last = b
	switch {
	case r.at == between && b == '<':
		r.at = opened
	case r.at == between || r.at == opened && (b == '!' || b == '?'):
		r.at = other
	case r.at == opened:
		r.at = inTag
	case r.at != inTag:
	case r.quote != 0:
		if b == r.quote {
			r.quote = 0
		}
	case b == '"' || b == '\'':
		r.quote = b
	default:
		if r.n++; r.n > maxTagBytes {
			return 0, ErrTag
		}
	}
	return b, nil
}

func (r *Reader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	b, err := r.ReadByte()
	if err != nil {
		return 0, err
	}
	p[0] = b
	return 1, nil
}

type tokens struct {
	src   *Reader
	dec   *xml.Decoder
	depth int
}

func (t *tokens) Token() (xml.Token, error) {
	t.src.NextToken()
	tok, err := t.dec.RawToken()
	switch tok.(type) {
	case xml.StartElement:
		if t.depth++; t.depth > maxDepth {
			return nil, ErrDepth
		}
	case xml.EndElement:
		t.depth--
	}
	return tok, err
}

// NewDecoder is xml.NewDecoder with the guard and a depth limit in place, also inside Decode and DecodeElement.
func NewDecoder(r io.Reader) *xml.Decoder {
	src := NewReader(r)
	return xml.NewTokenDecoder(&tokens{src: src, dec: xml.NewDecoder(src)})
}
