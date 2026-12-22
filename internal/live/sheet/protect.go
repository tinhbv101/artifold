package sheet

import (
	"encoding/json"
	"reflect"
	"slices"

	"teampages/internal/live"
)

const (
	protectedReason = "Vùng ô được bảo vệ — chỉ chủ trang và người được cấp quyền mới sửa được"
	ownerOnlyReason = "Chỉ chủ trang mới đặt hoặc gỡ vùng bảo vệ"
)

// OwnerOnly keeps protections to the page owner.
func OwnerOnly(ops []live.Op) error {
	for _, o := range ops {
		if o.Coll == "protections" {
			return &live.RefusedError{IDs: []string{o.ID}, Reason: ownerOnlyReason}
		}
	}
	return nil
}

// Protected refuses ops of a member not listed on a protection that change its cells, delete or move its rows or
// columns, add or move a row or column into it, or delete its tab. Row heights, column widths and new rows or columns
// outside it stay open to everyone.
func Protected(uid int64, read func(coll string) ([]live.Record, error), ops []live.Op) error {
	if !slices.ContainsFunc(ops, func(o live.Op) bool { return o.Coll == "rows" || o.Coll == "cols" || o.Coll == "tabs" }) {
		return nil
	}
	prots, err := read("protections")
	if err != nil {
		return err
	}
	var mine []live.Record
	for _, r := range prots {
		var d struct {
			Members []int64 `json:"members"`
			Gone    int     `json:"gone"`
		}
		if !r.Deleted && json.Unmarshal(r.Data, &d) == nil && d.Gone != 1 && !slices.Contains(d.Members, uid) {
			mine = append(mine, r)
		}
	}
	if len(mine) == 0 {
		return nil
	}
	recs := mine
	for _, coll := range []string{"tabs", "rows", "cols"} {
		rs, err := read(coll)
		if err != nil {
			return err
		}
		recs = append(recs, rs...)
	}
	g := load(recs, false)
	spans := g.protectedSpans(mine)
	for _, o := range ops {
		if g.hitsProtection(o, spans) {
			return &live.RefusedError{IDs: []string{o.ID}, Reason: protectedReason}
		}
	}
	return nil
}

func (g *Grid) protectedSpans(prots []live.Record) []span {
	var out []span
	for _, r := range prots {
		var d map[string]json.RawMessage
		_ = json.Unmarshal(r.Data, &d)
		toks, err := lex("="+str(d["range"]), true)
		if err != nil || len(toks) != 2 || toks[0].kind != tRef {
			continue
		}
		if s, ok := g.resolve(str(d["tab"]), toks[0].ref); ok {
			out = append(out, s)
		}
	}
	return out
}

func (g *Grid) hitsProtection(o live.Op, spans []span) bool {
	switch o.Coll {
	case "tabs":
		if o.Op != "delete" && !isOne(merged(g.raw[rkey{"tabs", o.ID}], o)["gone"]) {
			return false
		}
		return slices.ContainsFunc(spans, func(s span) bool { return s.tab == o.ID })
	case "rows", "cols":
		if g.landsInside(o, spans) {
			return true
		}
		raw, ok := g.raw[rkey{o.Coll, o.ID}]
		if !ok {
			return false
		}
		var old map[string]json.RawMessage
		_ = json.Unmarshal(raw, &old)
		tab := str(old["tab"])
		axes := g.rows
		if o.Coll == "cols" {
			axes = g.cols
		}
		a := axes[tab]
		if a == nil || a.rank[o.ID] == 0 {
			return false
		}
		n := a.rank[o.ID]
		next := merged(raw, o)
		if o.Op == "delete" || !sameJSON(old["tab"], next["tab"]) || !sameJSON(old["at"], next["at"]) || isOne(next["gone"]) {
			return slices.ContainsFunc(spans, func(s span) bool {
				return s.tab == tab && (o.Coll == "rows" && n >= s.r0 && n <= s.r1 || o.Coll == "cols" && n >= s.c0 && n <= s.c1)
			})
		}
		if o.Coll == "cols" {
			return false
		}
		for k := range keysOf(old, next) {
			c := g.cols[tab].rank[k]
			if rowFields[k] || c == 0 || sameJSON(old[k], next[k]) {
				continue
			}
			if slices.ContainsFunc(spans, func(s span) bool { return s.tab == tab && n >= s.r0 && n <= s.r1 && c >= s.c0 && c <= s.c1 }) {
				return true
			}
		}
	}
	return false
}

// landsInside reports whether a new or moved row or column ends up strictly between the first and last row or
// column of a protected span.
func (g *Grid) landsInside(o live.Op, spans []span) bool {
	if o.Op == "delete" {
		return false
	}
	raw := g.raw[rkey{o.Coll, o.ID}]
	var old map[string]json.RawMessage
	_ = json.Unmarshal(raw, &old)
	next := merged(raw, o)
	if isOne(next["gone"]) || raw != nil && sameJSON(old["tab"], next["tab"]) && sameJSON(old["at"], next["at"]) {
		return false
	}
	tab, at := str(next["tab"]), str(next["at"])
	axes := g.rows
	if o.Coll == "cols" {
		axes = g.cols
	}
	a := axes[tab]
	if a == nil {
		return false
	}
	return slices.ContainsFunc(spans, func(s span) bool {
		lo, hi := s.r0, s.r1
		if o.Coll == "cols" {
			lo, hi = s.c0, s.c1
		}
		return s.tab == tab && hi > lo && hi <= len(a.ats) && at > a.ats[lo-1] && at < a.ats[hi-1]
	})
}

// merged is the record an op would leave; a delete leaves an empty one.
func merged(raw json.RawMessage, o live.Op) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	switch o.Op {
	case "set":
		_ = json.Unmarshal(o.Data, &out)
	case "patch":
		_ = json.Unmarshal(raw, &out)
		for k, v := range o.Fields {
			if isNull(v) {
				delete(out, k)
			} else {
				out[k] = v
			}
		}
	}
	return out
}

func keysOf(a, b map[string]json.RawMessage) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func sameJSON(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var x, y any
	return json.Unmarshal(a, &x) == nil && json.Unmarshal(b, &y) == nil && reflect.DeepEqual(x, y)
}
