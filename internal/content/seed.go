package content

import (
	"bytes"
	"io"
	"strings"
)

// WithSeeds takes runtime marker to seed file. A page whose index.html references a marker, or cannot be read, answers 404
// for every seed name: such a file holds what live rules withhold, such as names and text deleted since.
func WithSeeds(byMarker map[string]string) Option {
	return func(o *options) { o.seeds = byMarker }
}

func (o options) hidesSeed(fileOnDisk func(string, int, string) string, tok Token, p string) bool {
	named := false
	for _, seed := range o.seeds {
		named = named || strings.EqualFold(p, seed)
	}
	if !named {
		return false
	}
	f, _, ok := openInVersion(fileOnDisk, tok, "index.html")
	if !ok {
		return true
	}
	defer f.Close()
	index, err := io.ReadAll(f)
	if err != nil {
		return true
	}
	for marker := range o.seeds {
		if bytes.Contains(index, []byte(marker)) {
			return true
		}
	}
	return false
}
