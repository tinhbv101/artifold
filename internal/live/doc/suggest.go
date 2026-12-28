package doc

import (
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"time"
	"unicode/utf8"

	"teampages/internal/live"
)

const (
	tocMarker      = "[TOC]"
	maxSuggestName = 200
)

var (
	suggestKeys = map[string]bool{"s": true, "k": true, "u": true, "n": true, "w": true}
	errViewOnly = errors.New("bạn chỉ có quyền đề xuất sửa chữ trong tài liệu này")
)

// Suggestion is one pending suggested change; Inserted and Deleted hold its text across every block it touches.
type Suggestion struct {
	ID       string `json:"id"`
	Block    string `json:"block"`
	Kind     string `json:"kind"`
	Inserted string `json:"inserted,omitempty"`
	Deleted  string `json:"deleted,omitempty"`
	By       string `json:"by"`
	UID      int64  `json:"uid"`
	At       int64  `json:"at"`
}

func validSuggestion(r map[string]json.RawMessage, allowed bool) error {
	sid, has := r["s"]
	if !has {
		for k := range suggestKeys {
			if _, ok := r[k]; ok {
				return errors.New("thông tin đề xuất thiếu mã đề xuất")
			}
		}
		return nil
	}
	if !allowed {
		return errors.New("ô bảng không nhận đề xuất")
	}
	if !live.ValidID(str(sid)) {
		return errors.New("mã đề xuất không hợp lệ")
	}
	if k := str(r["k"]); k != "+" && k != "-" {
		return errors.New(`loại đề xuất chỉ nhận "+" hoặc "-"`)
	}
	for _, f := range []string{"u", "w"} {
		if raw, ok := r[f]; ok {
			var n int64
			if json.Unmarshal(raw, &n) != nil || n < 0 {
				return errors.New("người đề xuất hoặc thời gian không hợp lệ")
			}
		}
	}
	if raw, ok := r["n"]; ok {
		var n string
		if json.Unmarshal(raw, &n) != nil || utf8.RuneCountInString(n) > maxSuggestName {
			return errors.New("tên người đề xuất không hợp lệ")
		}
	}
	return nil
}

func stampBlock(a live.Author, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error) {
	if a.ViewOnly {
		if old == nil || merged == nil {
			return nil, errViewOnly
		}
		for k := range mergedKeys(old, merged) {
			if k != "runs" && !sameValue(old[k], merged[k]) {
				return nil, errViewOnly
			}
		}
	}
	if merged["poll"] != nil {
		return stampPoll(old, merged)
	}
	if merged == nil || a.System() {
		return merged, nil
	}
	var oldRuns, newRuns []map[string]json.RawMessage
	_ = json.Unmarshal(old["runs"], &oldRuns)
	if raw, ok := merged["runs"]; ok && json.Unmarshal(raw, &newRuns) != nil {
		return merged, nil
	}
	out := merged
	if hasSuggestion(oldRuns) || hasSuggestion(newRuns) {
		stampRuns(a, oldRuns, newRuns, now)
		raw, err := Marshal(newRuns)
		if err != nil {
			return nil, err
		}
		out = maps.Clone(merged)
		if newRuns != nil {
			out["runs"] = raw
		}
	}
	if a.ViewOnly && !slices.Equal(viewerBase(typedRuns(old["runs"]), a.ID), viewerBase(typedRuns(out["runs"]), a.ID)) {
		return nil, errViewOnly
	}
	return out, nil
}

func mergedKeys(a, b map[string]json.RawMessage) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func sameValue(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}

func hasSuggestion(runs []map[string]json.RawMessage) bool {
	return slices.ContainsFunc(runs, func(r map[string]json.RawMessage) bool { return r["s"] != nil })
}

func stampRuns(a live.Author, oldRuns, newRuns []map[string]json.RawMessage, now time.Time) {
	known := map[string]map[string]json.RawMessage{}
	for _, r := range oldRuns {
		if sid := str(r["s"]); sid != "" && known[sid] == nil {
			known[sid] = map[string]json.RawMessage{"u": r["u"], "n": r["n"], "w": r["w"]}
		}
	}
	name, _ := json.Marshal(a.Name)
	fresh := map[string]json.RawMessage{"u": json.RawMessage(strconv.FormatInt(a.ID, 10)), "n": name, "w": json.RawMessage(strconv.FormatInt(now.Unix(), 10))}
	for _, r := range newRuns {
		if r["s"] == nil {
			continue
		}
		meta, ok := known[str(r["s"])]
		if !ok {
			meta = fresh
		}
		for k, v := range meta {
			if v == nil {
				delete(r, k)
			} else {
				r[k] = v
			}
		}
	}
}

func typedRuns(raw json.RawMessage) []Run {
	var runs []Run
	_ = json.Unmarshal(raw, &runs)
	return runs
}

func viewerBase(runs []Run, uid int64) []Run {
	var out []Run
	for _, r := range runs {
		if r.S != "" && r.U == uid {
			if r.K == "+" {
				continue
			}
			r = plain(r)
		}
		out = append(out, r)
	}
	return Normalize(out)
}

func plain(r Run) Run {
	r.S, r.K, r.U, r.N, r.W = "", "", 0, "", 0
	return r
}

func sameFormat(a, b Run) bool {
	a.T, b.T = "", ""
	return a == b
}

func settle(runs []Run, sid string, keep string) []Run {
	var out []Run
	for _, r := range runs {
		if r.S != "" && (sid == "" || r.S == sid) {
			if r.K != keep {
				continue
			}
			r = plain(r)
		}
		out = append(out, r)
	}
	return Normalize(out)
}

// Accept applies the suggestion sid ("" for every suggestion) to the runs.
func Accept(runs []Run, sid string) []Run { return settle(runs, sid, "+") }

// Reject drops the suggestion sid ("" for every suggestion) from the runs.
func Reject(runs []Run, sid string) []Run { return settle(runs, sid, "-") }

// BaseRuns is the accepted text: suggested insertions left out, suggested deletions kept.
func BaseRuns(runs []Run) []Run { return Reject(runs, "") }

// Suggestions lists the pending suggestions in document order.
func Suggestions(blocks []Block) []Suggestion {
	var out []Suggestion
	at := map[string]int{}
	for _, b := range blocks {
		for _, r := range b.Runs {
			if r.S == "" {
				continue
			}
			i, ok := at[r.S]
			if !ok {
				i = len(out)
				at[r.S] = i
				out = append(out, Suggestion{ID: r.S, Block: b.ID, By: r.N, UID: r.U, At: r.W})
			}
			if r.K == "+" {
				out[i].Inserted += r.T
			} else {
				out[i].Deleted += r.T
			}
		}
	}
	for i := range out {
		switch {
		case out[i].Inserted == "":
			out[i].Kind = "delete"
		case out[i].Deleted == "":
			out[i].Kind = "insert"
		default:
			out[i].Kind = "replace"
		}
	}
	return out
}

// SuggestedBy reports whether any of the block records holds a suggestion by uid.
func SuggestedBy(recs []live.Record, uid int64) bool {
	for _, r := range recs {
		if r.Coll != "blocks" || r.Deleted {
			continue
		}
		var b Block
		if json.Unmarshal(r.Data, &b) == nil && slices.ContainsFunc(b.Runs, func(x Run) bool { return x.S != "" && x.U == uid }) {
			return true
		}
	}
	return false
}

func publicBlock(r live.Record) live.Record {
	if r.Coll != "blocks" {
		return r
	}
	r = withoutPrivate(r)
	var d map[string]json.RawMessage
	if json.Unmarshal(r.Data, &d) != nil || d["runs"] == nil {
		return r
	}
	runs := typedRuns(d["runs"])
	if !slices.ContainsFunc(runs, func(x Run) bool { return x.S != "" }) {
		return r
	}
	base := BaseRuns(runs)
	if base == nil {
		base = []Run{}
	}
	raw, err := json.Marshal(base)
	if err != nil {
		return r
	}
	d["runs"] = raw
	data, err := json.Marshal(d)
	if err != nil {
		return r
	}
	r.Data = data
	return r
}
