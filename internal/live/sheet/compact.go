package sheet

import (
	"cmp"
	"context"
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"

	"teampages/internal/live"
)

// GoneRetention is how long a gone tab, row or column stays before compaction may drop it.
const GoneRetention = 30 * 24 * time.Hour

// Compact drops old unreferenced gone records and re-keys long keys, as one batch by no user; it returns the seq.
func Compact(ctx context.Context, srv *live.Server, pageID string, now time.Time) (int64, error) {
	cut := now.Add(-GoneRetention).Unix()
	cards, err := srv.Naming(ctx, "dashboard", "cards", pageID)
	if err != nil {
		return 0, err
	}
	return srv.Maintain(ctx, pageID, Kind.Name, MaxRecords+1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		// Re-keying moves every row under open editors' feet; a later pass does it when nobody edits.
		return compactOps(recs, cut, len(srv.Editors(pageID)) == 0, pinnedBy(cards, pageID)), nil
	})
}

// pinnedBy are the rows and columns the dashboard cards pin on the sheet.
func pinnedBy(cards []json.RawMessage, pageID string) map[string]bool {
	refs := map[string]bool{}
	for _, data := range cards {
		var c struct {
			Source struct {
				Page string `json:"page"`
				At   Pin    `json:"at"`
			} `json:"source"`
		}
		if json.Unmarshal(data, &c) != nil || c.Source.Page != pageID {
			continue
		}
		for _, id := range []string{c.Source.At.R0, c.Source.At.R1, c.Source.At.C0, c.Source.At.C1} {
			refs[id] = true
		}
	}
	return refs
}

type crec struct {
	d       map[string]json.RawMessage
	p       place
	updated int64
}

var null = json.RawMessage("null")

// compactOps drops gone records older than cut whose id is not in refs; refs gains every live formula's references.
func compactOps(recs []live.Record, cut int64, rekey bool, refs map[string]bool) []live.Op {
	byColl := map[string]map[string]crec{"meta": {}, "tabs": {}, "rows": {}, "cols": {}, "charts": {}, "validations": {}, "condfmts": {}}
	for _, r := range recs {
		if m := byColl[r.Coll]; m != nil && !r.Deleted {
			d := map[string]json.RawMessage{}
			_ = json.Unmarshal(r.Data, &d)
			m[r.ID] = crec{d, decode(r), r.Updated}
		}
	}
	tabs, rows, cols := byColl["tabs"], byColl["rows"], byColl["cols"]
	old := func(x crec) bool { return x.p.gone && x.updated < cut }
	liveTab := func(id string) bool { t, ok := tabs[id]; return ok && !t.p.gone }
	liveCol := func(id, tab string) bool { c, ok := cols[id]; return ok && !c.p.gone && c.p.tab == tab }

	for _, x := range rows {
		if x.p.gone || !liveTab(x.p.tab) {
			continue
		}
		for k, v := range x.d {
			if !rowFields[k] && liveCol(k, x.p.tab) {
				addRefs(v, refs)
			}
		}
	}

	for coll := range objectCaps {
		for _, x := range byColl[coll] {
			if !x.p.gone && liveTab(x.p.tab) {
				objectRefs(x.d, refs)
			}
		}
	}

	dels := map[rkey]bool{}
	for id, t := range tabs {
		if old(t) && !refs[id] {
			dels[rkey{"tabs", id}] = true
		}
	}
	for coll := range objectCaps {
		for id, x := range byColl[coll] {
			if old(x) || dels[rkey{"tabs", x.p.tab}] || !liveTab(x.p.tab) && x.updated < cut {
				dels[rkey{coll, id}] = true
			}
		}
	}
	for _, coll := range []string{"rows", "cols"} {
		for id, x := range byColl[coll] {
			t, ok := tabs[x.p.tab]
			switch {
			case dels[rkey{"tabs", x.p.tab}]: // goes with its tab
				dels[rkey{coll, id}] = true
			case !ok: // orphan: dropped once old, like gone records
				if x.updated < cut {
					dels[rkey{coll, id}] = true
				}
			case t.p.gone: // kept with its still-referenced tab
			case old(x) && !refs[id]:
				dels[rkey{coll, id}] = true
			}
		}
	}

	patch := map[rkey]map[string]json.RawMessage{}
	field := func(k rkey, f string, v json.RawMessage) {
		if patch[k] == nil {
			patch[k] = map[string]json.RawMessage{}
		}
		patch[k][f] = v
	}
	// Cells nobody can see again: in old gone rows, old gone or dropped columns, or columns of no such tab.
	for id, x := range rows {
		if dels[rkey{"rows", id}] || !liveTab(x.p.tab) {
			continue
		}
		for k := range x.d {
			if rowFields[k] {
				continue
			}
			c, ok := cols[k]
			orphan := (!ok || c.p.tab != x.p.tab) && x.updated < cut
			if old(x) || orphan || dels[rkey{"cols", k}] || ok && old(c) {
				field(rkey{"rows", id}, k, null)
			}
		}
	}
	// Re-key a live tab's rows or columns, gone ones included, so ranges keep their ends.
	for tabID := range tabs {
		if !rekey || !liveTab(tabID) {
			continue
		}
		for _, coll := range []string{"rows", "cols"} {
			var es []entry
			long := false
			for id, x := range byColl[coll] {
				if x.p.tab == tabID && !dels[rkey{coll, id}] {
					es = append(es, entry{id, x.p.at, tabID})
					long = long || NeedsRekey(x.p.at)
				}
			}
			if !long {
				continue
			}
			slices.SortFunc(es, func(a, b entry) int { return cmp.Or(strings.Compare(a.at, b.at), strings.Compare(a.id, b.id)) })
			for i, k := range Rekey(len(es)) {
				if k != es[i].at {
					field(rkey{coll, es[i].id}, "at", js(k))
				}
			}
		}
	}
	if meta, ok := byColl["meta"]["sheet"]; ok {
		var ids []string
		_ = json.Unmarshal(meta.d["tabs"], &ids)
		kept := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return dels[rkey{"tabs", id}] })
		if len(kept) != len(ids) {
			field(rkey{"meta", "sheet"}, "tabs", js(kept))
		}
	}

	var ops []live.Op
	for _, k := range sortedKeys(dels) {
		ops = append(ops, live.Op{Op: "delete", Coll: k.coll, ID: k.id})
	}
	for _, k := range sortedKeys(patch) {
		ops = append(ops, live.Op{Op: "patch", Coll: k.coll, ID: k.id, Fields: patch[k]})
	}
	return ops
}

// reclaimOps frees records for a batch that hit MaxRecords: gone tabs, rows and columns of any age that
// no live formula and nothing in the batch names, plus orphans. Cell cleanup frees no record, so it waits.
func reclaimOps(recs []live.Record, batch []live.Op) []live.Op {
	keep := map[string]bool{}
	for _, o := range batch {
		keep[o.ID] = true
		var d map[string]json.RawMessage
		_ = json.Unmarshal(o.Data, &d)
		for _, m := range []map[string]json.RawMessage{d, o.Fields} {
			for k, v := range m {
				if k == "tab" {
					var tab string
					_ = json.Unmarshal(v, &tab)
					keep[tab] = true
				}
				addRefs(v, keep)
			}
		}
	}
	var out []live.Op
	for _, o := range compactOps(recs, math.MaxInt64, false, keep) {
		if o.Op == "delete" || o.Coll == "meta" {
			out = append(out, o)
		}
	}
	return out
}

func sortedKeys[V any](m map[rkey]V) []rkey {
	keys := make([]rkey, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b rkey) int { return cmp.Or(strings.Compare(a.coll, b.coll), strings.Compare(a.id, b.id)) })
	return keys
}

// addRefs collects the tab, row and column ids a stored formula cell references.
func addRefs(cell json.RawMessage, refs map[string]bool) {
	var c map[string]json.RawMessage
	var in string
	if json.Unmarshal(cell, &c) != nil || json.Unmarshal(c["in"], &in) != nil || !strings.HasPrefix(in, "=") {
		return
	}
	toks, err := lex(in, true)
	if err != nil {
		return
	}
	for _, t := range toks {
		if t.kind != tRef {
			continue
		}
		for _, e := range []refEnd{t.ref.a, t.ref.b} {
			for _, id := range []string{e.tab, e.row, e.col} {
				if id != "" {
					refs[id] = true
				}
			}
		}
	}
}
