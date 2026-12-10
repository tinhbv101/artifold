package design

import (
	"strings"

	"teampages/internal/live"
	"teampages/internal/search"
)

// Text is the title, then each artboard's name and visible HTML text, then comment threads.
func Text(recs []live.Record) string {
	d := Load(recs)
	parts := []string{d.Title()}
	for _, a := range d.Artboards() {
		h, _ := d.HTML(a.ID)
		parts = append(parts, a.Name, search.HTMLText(strings.NewReader(h), search.MaxBody))
	}
	for _, c := range d.Threads(false) {
		parts = append(parts, c.Text)
		for _, r := range c.Replies {
			parts = append(parts, r.Text)
		}
	}
	return live.JoinText(parts)
}
