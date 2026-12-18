package live

import (
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// BoardText is the board's title, then each element's text, label and table cells.
func BoardText(recs []Record) string {
	var parts []string
	for _, r := range recs {
		if !r.Deleted && r.Coll == "meta" && r.ID == "board" {
			var m struct{ Title json.RawMessage }
			_ = json.Unmarshal(r.Data, &m)
			parts = append(parts, Scalar(m.Title))
		}
	}
	for _, r := range recs {
		if r.Deleted || r.Coll != "elements" || hiddenElement(r) {
			continue
		}
		var el map[string]json.RawMessage
		_ = json.Unmarshal(r.Data, &el) // a bad record reads as empty
		parts = append(parts, Scalar(el["text"]), Scalar(el["label"]))
		parts = append(parts, tableCells(el)...)
		parts = append(parts, guardTexts(el)...)
		parts = append(parts, recordTexts(el)...)
	}
	return JoinText(parts)
}

// tableCells lists a table's cells by row, then column, each ranked by "at".
func tableCells(el map[string]json.RawMessage) []string {
	var cols, rows map[string]map[string]json.RawMessage
	if json.Unmarshal(el["cols"], &cols) != nil || json.Unmarshal(el["rows"], &rows) != nil {
		return nil
	}
	var out []string
	for _, rid := range byAt(rows) {
		for _, cid := range byAt(cols) {
			out = append(out, Scalar(rows[rid][cid]))
		}
	}
	return out
}

func byAt(m map[string]map[string]json.RawMessage) []string {
	at := func(id string) float64 { f, _ := strconv.ParseFloat(string(m[id]["at"]), 64); return f }
	return slices.SortedFunc(maps.Keys(m), func(a, b string) int { return cmp.Or(cmp.Compare(at(a), at(b)), strings.Compare(a, b)) })
}

// Scalar renders a JSON string or number as text; anything else is "".
func Scalar(raw json.RawMessage) string {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return ""
	}
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

// JoinText joins non-blank parts with one space.
func JoinText(parts []string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return strings.TrimSpace(s) == "" }), " ")
}

// OnCommit registers fn to run after every committed batch that changed records; it runs under the write lock, so fn must not block.
func (s *Server) OnCommit(fn func(pageID, kind string, a Author, res Result)) { s.onCommit = fn }
