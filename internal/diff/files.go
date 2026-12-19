package diff

import (
	"bytes"
	"maps"
	"slices"
	"unicode/utf8"
)

const (
	Added   = "added"
	Removed = "removed"
	Changed = "changed"
)

// FileChange is one file that differs between two versions; Hunks is empty for binary, too large and line-ending-only changes.
type FileChange struct {
	Path     string `json:"path"`
	Status   string `json:"status"`
	OldSize  int64  `json:"old_size"`
	NewSize  int64  `json:"new_size"`
	Binary   bool   `json:"binary,omitempty"`
	TooLarge bool   `json:"too_large,omitempty"`
	EOLOnly  bool   `json:"eol_only,omitempty"`
	Hunks    []Hunk `json:"hunks,omitempty"`
}

func isText(b []byte) bool { return utf8.Valid(b) && bytes.IndexByte(b, 0) < 0 }

// Files lists the files added, removed or changed from before to after, by path.
func Files(before, after map[string][]byte) []FileChange {
	paths := slices.Sorted(maps.Keys(before))
	for p := range after {
		if _, ok := before[p]; !ok {
			paths = append(paths, p)
		}
	}
	slices.Sort(paths)
	var out []FileChange
	for _, p := range paths {
		a, inA := before[p]
		b, inB := after[p]
		if inA && inB && bytes.Equal(a, b) {
			continue
		}
		fc := FileChange{Path: p, Status: Changed, OldSize: int64(len(a)), NewSize: int64(len(b))}
		switch {
		case !inA:
			fc.Status = Added
		case !inB:
			fc.Status = Removed
		}
		out = append(out, fileHunks(fc, a, b))
	}
	return out
}

func fileHunks(fc FileChange, a, b []byte) FileChange {
	if !isText(a) || !isText(b) {
		fc.Binary = true
		return fc
	}
	hs, err := Lines(string(a), string(b))
	switch {
	case err != nil:
		fc.TooLarge = true
	case len(hs) == 0 && fc.Status == Changed:
		fc.EOLOnly = true
	default:
		fc.Hunks = hs
	}
	return fc
}
