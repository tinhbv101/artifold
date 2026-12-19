package doc

import (
	"reflect"
	"strings"

	"teampages/internal/diff"
	"teampages/internal/live"
)

// BlockChange is one block added, removed, moved or changed; Text is the block as Markdown, Spans the word diff of a changed one.
type BlockChange struct {
	ID     string      `json:"id"`
	Status string      `json:"status"`
	Type   string      `json:"type"`
	Text   string      `json:"text,omitempty"`
	Spans  []diff.Span `json:"spans,omitempty"`
}

const embeddedImage = "ảnh nhúng"

func blockText(b Block) string {
	if strings.HasPrefix(b.Src, "data:") {
		b.Src = embeddedImage
	}
	return strings.TrimSpace(ToMarkdown([]Block{b}))
}

func sameBlock(a, b Block) bool {
	a.At, b.At = "", ""
	return reflect.DeepEqual(a, b)
}

// Diff lists the blocks that differ between two doc states, in the order of the newer one with removed blocks where they were.
func Diff(before, after []live.Record) []BlockChange {
	a, b := Load(before).Blocks(), Load(after).Blocks()
	inA, inB := map[string]Block{}, map[string]bool{}
	for _, x := range a {
		inA[x.ID] = x
	}
	for _, x := range b {
		inB[x.ID] = true
	}
	var out []BlockChange
	i, j := 0, 0
	for _, op := range diff.Edits(len(a), len(b), func(i, j int) bool { return a[i].ID == b[j].ID }) {
		switch op {
		case diff.Same:
			if !sameBlock(a[i], b[j]) {
				out = append(out, BlockChange{ID: b[j].ID, Status: "changed", Type: b[j].Type, Spans: diff.Inline(blockText(a[i]), blockText(b[j]))})
			}
			i, j = i+1, j+1
		case diff.Del:
			if !inB[a[i].ID] {
				out = append(out, BlockChange{ID: a[i].ID, Status: "removed", Type: a[i].Type, Text: blockText(a[i])})
			}
			i++
		case diff.Add:
			out = append(out, added(inA, b[j]))
			j++
		}
	}
	return out
}

func added(inA map[string]Block, b Block) BlockChange {
	old, moved := inA[b.ID]
	switch {
	case !moved:
		return BlockChange{ID: b.ID, Status: "added", Type: b.Type, Text: blockText(b)}
	case sameBlock(old, b):
		return BlockChange{ID: b.ID, Status: "moved", Type: b.Type, Text: blockText(b)}
	}
	return BlockChange{ID: b.ID, Status: "moved", Type: b.Type, Spans: diff.Inline(blockText(old), blockText(b))}
}
