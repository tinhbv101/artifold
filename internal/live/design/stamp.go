package design

import (
	"encoding/json"
	"errors"
	"time"

	"teampages/internal/live"
)

// Stamp sets comment authorship from the writer and keeps it, board and parent fixed; only the author (or the
// system) changes anything but resolved. Only the system hard-deletes comments and artboards.
func Stamp(a live.Author, op live.Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	if op.Coll == "artboards" && merged == nil && !a.System() {
		return nil, errors.New("artboard chỉ xoá mềm (gone)")
	}
	if op.Coll != "comments" {
		return merged, nil
	}
	return live.StampComment(a, old, merged, now, "board", "parent")
}
