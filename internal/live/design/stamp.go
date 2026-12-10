package design

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strconv"
	"time"

	"teampages/internal/live"
)

var authorFields = []string{"by", "uid", "at"}

// Stamp sets comment authorship from the writer and keeps it, board and parent fixed; only the author (or the
// system) changes anything but resolved. Only the system hard-deletes comments and artboards.
func Stamp(a live.Author, op live.Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	if op.Coll == "artboards" && merged == nil && a.ID != 0 {
		return nil, errors.New("artboard chỉ xoá mềm (gone)")
	}
	if op.Coll != "comments" {
		return merged, nil
	}
	if merged == nil {
		if a.ID != 0 {
			return nil, errors.New("bình luận chỉ được xoá bằng cách đánh dấu gone")
		}
		return nil, nil
	}
	out := maps.Clone(merged)
	if old == nil {
		name, _ := json.Marshal(a.Name) // a string always encodes
		out["by"], out["uid"], out["at"] = name, json.RawMessage(strconv.FormatInt(a.ID, 10)), json.RawMessage(strconv.FormatInt(now.Unix(), 10))
		return out, nil
	}
	for _, f := range authorFields {
		if v, ok := old[f]; ok {
			out[f] = v
		} else {
			delete(out, f)
		}
	}
	// A moved thread or reply could strand replies on another board.
	if !sameJSON(old["board"], out["board"]) || !sameJSON(old["parent"], out["parent"]) {
		return nil, errors.New("không đổi được artboard hoặc chuỗi của bình luận")
	}
	var uid int64
	_ = json.Unmarshal(old["uid"], &uid)
	if a.ID == 0 || a.ID == uid {
		return out, nil
	}
	for k := range keys(old, out) {
		if k != "resolved" && !sameJSON(old[k], out[k]) {
			return nil, errors.New("chỉ người viết được sửa hoặc xoá bình luận này")
		}
	}
	return out, nil
}

func keys(ms ...map[string]json.RawMessage) map[string]bool {
	out := map[string]bool{}
	for _, m := range ms {
		for k := range m {
			out[k] = true
		}
	}
	return out
}

// sameJSON compares decoded values, so stored compact JSON equals a client's spaced or escaped form.
func sameJSON(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}
