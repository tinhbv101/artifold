package design

import (
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"teampages/internal/live"
)

// GoneRetention is how long a gone artboard stays, so undo works, before compaction drops it.
const GoneRetention = 30 * 24 * time.Hour

// Compact drops artboards gone for GoneRetention with their html and comments, as one batch by no user.
func Compact(ctx context.Context, srv *live.Server, pageID string, now time.Time) (int64, error) {
	cut := now.Add(-GoneRetention).Unix()
	return srv.EditAsSystem(ctx, pageID, Kind.Name, MaxRecords+1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return compactOps(recs, cut, nil), nil
	})
}

// reclaimOps frees records for a batch that hit MaxRecords: gone artboards and gone comments of any age that
// the batch does not name (by op id, board, parent or meta.order).
func reclaimOps(recs []live.Record, batch []live.Op) []live.Op {
	keep := map[string]bool{}
	for _, o := range batch {
		keep[o.ID] = true
		var d map[string]json.RawMessage
		_ = json.Unmarshal(o.Data, &d)
		for _, m := range []map[string]json.RawMessage{d, o.Fields} {
			keep[str(m["board"])], keep[str(m["parent"])] = true, true
			var order []string
			_ = json.Unmarshal(m["order"], &order)
			for _, id := range order {
				keep[id] = true
			}
		}
	}
	return compactOps(recs, math.MaxInt64, keep)
}

type crec struct {
	d       map[string]json.RawMessage
	updated int64
}

// compactOps deletes, when last written before cut and not in keep: gone artboards with their html and comments
// (removed from meta.order too), gone threads with all their replies, and gone replies.
func compactOps(recs []live.Record, cut int64, keep map[string]bool) []live.Op {
	byColl := map[string]map[string]crec{"meta": {}, "artboards": {}, "html": {}, "comments": {}}
	for _, r := range recs {
		if m := byColl[r.Coll]; m != nil && !r.Deleted {
			d := map[string]json.RawMessage{}
			_ = json.Unmarshal(r.Data, &d)
			m[r.ID] = crec{d, r.Updated}
		}
	}
	old := func(id string, x crec) bool { return isOne(x.d["gone"]) && x.updated < cut && !keep[id] }
	drop := map[string]bool{} // artboard ids
	for id, x := range byColl["artboards"] {
		drop[id] = old(id, x)
	}
	replies := map[string][]string{}
	for id, x := range byColl["comments"] {
		if p := str(x.d["parent"]); p != "" {
			replies[p] = append(replies[p], id)
		}
	}
	dropC := map[string]bool{}
	for id, x := range byColl["comments"] {
		switch {
		case drop[str(x.d["board"])]:
			dropC[id] = true
		case str(x.d["parent"]) != "":
			dropC[id] = dropC[id] || old(id, x)
		case old(id, x) && !slices.ContainsFunc(replies[id], func(r string) bool { return keep[r] }):
			dropC[id] = true
			for _, r := range replies[id] {
				dropC[r] = true
			}
		}
	}
	var ops []live.Op
	for _, coll := range []string{"artboards", "html", "comments"} {
		for id := range byColl[coll] {
			if coll == "comments" && dropC[id] || coll != "comments" && drop[id] {
				ops = append(ops, live.Op{Op: "delete", Coll: coll, ID: id})
			}
		}
	}
	if len(ops) == 0 {
		return nil
	}
	meta := byColl["meta"]["design"].d
	var order []string
	_ = json.Unmarshal(meta["order"], &order)
	if kept := slices.DeleteFunc(slices.Clone(order), func(id string) bool { return drop[id] }); len(kept) != len(order) {
		b, _ := Marshal(kept) // a string slice always encodes
		ops = append(ops, live.Op{Op: "patch", Coll: "meta", ID: "design", Fields: map[string]json.RawMessage{"order": b}})
	}
	slices.SortFunc(ops, func(a, b live.Op) int {
		return strings.Compare(a.Op+" "+a.Coll+"/"+a.ID, b.Op+" "+b.Coll+"/"+b.ID)
	})
	return ops
}
