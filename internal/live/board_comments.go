package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxCommentRunes  = 2000
	MaxThreadReplies = 100
	MaxBoardComments = 500
)

var boardCommentKeys = map[string]bool{"x": true, "y": true, "el": true, "text": true, "by": true, "uid": true, "at": true,
	"parent": true, "resolved": true, "gone": true, "guest": true, "re": true}

func validBoardComment(id string, d map[string]json.RawMessage) error {
	for k, v := range d {
		if !boardCommentKeys[k] {
			return fmt.Errorf("trường %s không được hỗ trợ", k)
		}
		if isNull(v) {
			return fmt.Errorf("trường %s không được là null", k)
		}
	}
	if raw, ok := d["re"]; ok {
		if err := ValidReactions(raw); err != nil {
			return err
		}
	}
	var text string
	gone := string(bytes.TrimSpace(d["gone"])) == "1"
	if json.Unmarshal(d["text"], &text) != nil || (strings.TrimSpace(text) == "" && !gone) || utf8.RuneCountInString(text) > MaxCommentRunes {
		return fmt.Errorf("bình luận dài 1–%d ký tự", MaxCommentRunes)
	}
	var by string
	var uid, at int64
	if json.Unmarshal(d["by"], &by) != nil || json.Unmarshal(d["uid"], &uid) != nil || json.Unmarshal(d["at"], &at) != nil || uid < 0 || at < 0 {
		return errors.New("thiếu người viết hoặc thời gian của bình luận")
	}
	if raw, ok := d["parent"]; ok {
		var p string
		if json.Unmarshal(raw, &p) != nil || !ValidID(p) || p == id {
			return errors.New("parent không hợp lệ")
		}
		if d["x"] != nil || d["y"] != nil || d["el"] != nil || d["resolved"] != nil {
			return errors.New("trả lời không có ghim và không đóng riêng được")
		}
		return oneFlags(d, "gone", "guest")
	}
	limit := maxStyleNumber
	if raw, ok := d["el"]; ok {
		var el string
		if json.Unmarshal(raw, &el) != nil || !ValidID(el) {
			return errors.New("el phải là mã phần tử")
		}
		limit = 1
	}
	for _, f := range []string{"x", "y"} {
		var v float64
		if !isNumber(d[f]) || json.Unmarshal(d[f], &v) != nil || math.Abs(v) > limit || (limit == 1 && v < 0) {
			return fmt.Errorf("%s của ghim không hợp lệ", f)
		}
	}
	return oneFlags(d, "resolved", "gone", "guest")
}

func oneFlags(d map[string]json.RawMessage, fs ...string) error {
	for _, f := range fs {
		if raw, ok := d[f]; ok && string(raw) != "1" {
			return fmt.Errorf("%s chỉ nhận giá trị 1", f)
		}
	}
	return nil
}

func boardStamp(a Author, op Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	if op.Coll != "comments" {
		return retroStamp(a, op, old, merged, now)
	}
	out, err := StampComment(a, old, merged, now, "parent", "el")
	if err != nil || out == nil || string(bytes.TrimSpace(out["gone"])) != "1" {
		return out, err
	}
	out["text"] = json.RawMessage(`""`)
	return out, nil
}

var commentAuthorFields = []string{"by", "uid", "at", "guest"}

// StampComment sets comment authorship from the writer and keeps it and the fixed fields unchanged; only the
// author (or the system) changes anything but resolved, and only the system hard-deletes.
func StampComment(a Author, old, merged map[string]json.RawMessage, now time.Time, fixed ...string) (map[string]json.RawMessage, error) {
	if merged == nil {
		if !a.System() {
			return nil, errors.New("bình luận chỉ được xoá bằng cách đánh dấu gone")
		}
		return nil, nil
	}
	if a.Guest && old != nil {
		return nil, errors.New("khách không sửa được bình luận đã có")
	}
	out := maps.Clone(merged)
	if old == nil {
		if !a.System() {
			delete(out, "re")
		}
		if a.Guest {
			out["guest"] = json.RawMessage(`1`)
		} else if a.ID != 0 {
			delete(out, "guest")
		}
		name, _ := json.Marshal(a.Name)
		out["by"], out["uid"], out["at"] = name, json.RawMessage(strconv.FormatInt(a.ID, 10)), json.RawMessage(strconv.FormatInt(now.Unix(), 10))
		return out, nil
	}
	for _, f := range commentAuthorFields {
		if v, ok := old[f]; ok {
			out[f] = v
		} else {
			delete(out, f)
		}
	}
	if !a.System() {
		re, err := stampReactions(a.ID, old["re"], out["re"])
		if err != nil {
			return nil, err
		}
		if out["re"] = re; re == nil {
			delete(out, "re")
		}
	}
	for _, f := range fixed {
		if !sameJSON(old[f], out[f]) {
			return nil, errors.New("không đổi được chỗ gắn hoặc chuỗi của bình luận")
		}
	}
	var uid int64
	_ = json.Unmarshal(old["uid"], &uid)
	if a.System() || a.ID == uid {
		return out, nil
	}
	hideable := string(old["guest"]) == "1" || (uid == 0 && old["uid"] != nil)
	free := func(k string) bool { return k == "resolved" || k == "re" || (k == "gone" && hideable) }
	for k := range old {
		if !free(k) && !sameJSON(old[k], out[k]) {
			return nil, errors.New("chỉ người viết được sửa hoặc xoá bình luận này")
		}
	}
	for k := range out {
		if _, ok := old[k]; !ok && !free(k) {
			return nil, errors.New("chỉ người viết được sửa hoặc xoá bình luận này")
		}
	}
	return out, nil
}

func sameJSON(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

type boardComment struct {
	Parent string `json:"parent"`
	El     string `json:"el"`
	Gone   int    `json:"gone"`
}

func boardCheck(read func(coll string) ([]Record, error), ops []Op) error {
	touched := false
	for _, o := range ops {
		touched = touched || (o.Coll == "comments" && o.Op != "delete")
	}
	if !touched {
		return nil
	}
	recs, err := read("comments")
	if err != nil {
		return err
	}
	all := map[string]boardComment{}
	replies := map[string]int{}
	live := 0
	for _, r := range recs {
		var c boardComment
		_ = json.Unmarshal(r.Data, &c)
		all[r.ID] = c
		if c.Gone == 0 {
			live++
		}
		if c.Parent != "" && c.Gone == 0 {
			replies[c.Parent]++
		}
	}
	var els map[string]bool
	for _, o := range ops {
		c, ok := all[o.ID]
		if o.Coll != "comments" || o.Op == "delete" || !ok {
			continue
		}
		refuse := func(reason string) error { return &RefusedError{IDs: []string{o.ID}, Reason: reason} }
		if live > MaxBoardComments {
			return refuse(fmt.Sprintf("bảng có tối đa %d bình luận", MaxBoardComments))
		}
		if c.Parent != "" {
			root, ok := all[c.Parent]
			if !ok || root.Parent != "" {
				return refuse("chuỗi bình luận không còn")
			}
			if replies[c.Parent] > MaxThreadReplies {
				return refuse(fmt.Sprintf("mỗi chuỗi có tối đa %d trả lời", MaxThreadReplies))
			}
			continue
		}
		if c.El != "" && o.Op == "set" {
			if els == nil {
				if els, err = liveIDs(read, "elements"); err != nil {
					return err
				}
			}
			if !els[c.El] {
				return refuse("phần tử được ghim không còn")
			}
		}
	}
	return nil
}

func liveIDs(read func(coll string) ([]Record, error), coll string) (map[string]bool, error) {
	recs, err := read(coll)
	out := map[string]bool{}
	for _, r := range recs {
		out[r.ID] = true
	}
	return out, err
}

// GoneCommentRetention is how long a gone board comment stays before CompactBoard deletes it.
const GoneCommentRetention = 30 * 24 * time.Hour

// CompactBoard deletes comments gone for GoneCommentRetention, keeping a thread while any reply stays, as one batch by no user.
func CompactBoard(ctx context.Context, srv *Server, pageID string, now time.Time) (int64, error) {
	cut := now.Add(-GoneCommentRetention).Unix()
	return srv.EditAsSystem(ctx, pageID, Board.Name, MaxRecords+1, func(_ int64, recs []Record) ([]Op, error) {
		return goneCommentOps(recs, cut), nil
	})
}

func goneCommentOps(recs []Record, cut int64) []Op {
	old, kept := map[string]bool{}, map[string]bool{}
	for _, r := range recs {
		if r.Coll != "comments" || r.Deleted {
			continue
		}
		var c boardComment
		_ = json.Unmarshal(r.Data, &c)
		old[r.ID] = c.Gone == 1 && r.Updated < cut
		if c.Parent != "" && !old[r.ID] {
			kept[c.Parent] = true
		}
	}
	var ops []Op
	for id, drop := range old {
		if drop && !kept[id] {
			ops = append(ops, Op{Op: "delete", Coll: "comments", ID: id})
		}
	}
	slices.SortFunc(ops, func(a, b Op) int { return strings.Compare(a.ID, b.ID) })
	return ops
}
