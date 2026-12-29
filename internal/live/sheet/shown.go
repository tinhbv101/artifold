package sheet

import (
	"encoding/json"
	"maps"
	"slices"

	"teampages/internal/live"
)

// shownRecords hides deleted tabs and objects with all they hold, the cells of deleted columns, and lists and colour rules on deleted cells. A deleted row or column stays as an
// empty mark, so a range that ends on it covers the same cells.
func shownRecords(read func(coll string) ([]live.Record, error), recs []live.Record) ([]live.Record, error) {
	tabRecs, err := read("tabs")
	if err != nil {
		return nil, err
	}
	colRecs, err := read("cols")
	if err != nil {
		return nil, err
	}
	tabs, cols := map[string]bool{}, map[string]string{}
	for _, r := range tabRecs {
		tabs[r.ID] = !decode(r).gone
	}
	for _, r := range colRecs {
		if p := decode(r); !p.gone {
			cols[r.ID] = p.tab
		}
	}
	left, err := rangeLeft(read, tabRecs, colRecs, recs)
	if err != nil {
		return nil, err
	}
	return live.EditShown(recs, func(r live.Record, d map[string]json.RawMessage) (keep, changed bool) {
		_, object := objectCaps[r.Coll]
		tab, gone := str(d["tab"]), isOne(d["gone"])
		switch {
		case r.Coll == "meta":
			return true, false
		case r.Coll == "tabs":
			return tabs[r.ID], false
		case !tabs[tab] || object && gone:
			return false, false
		case object:
			return !ranged[r.Coll] || left(d), false
		}
		for k := range d {
			mark := k == "tab" || k == "at" || k == "gone"
			if gone && !mark || r.Coll == "rows" && !rowFields[k] && cols[k] != tab {
				delete(d, k)
				changed = true
			}
		}
		return true, changed
	})
}

func reveals(w live.Written) bool {
	return (w.Coll == "tabs" || w.Coll == "cols" || w.Coll == "rows") && w.Returned()
}

// beside sends lists and colour rules again when rows or columns change, for their range may have cells again or none any more.
func beside(w live.Written) []string {
	if (w.Coll == "rows" || w.Coll == "cols") && w.Placed() {
		return slices.Collect(maps.Keys(ranged))
	}
	return nil
}

// ranged are the objects nobody sees once their range is gone; a chart or a pivot then still shows its title.
var ranged = map[string]bool{"validations": true, "condfmts": true}

// rangeLeft tells whether anything is left of an object's range.
func rangeLeft(read func(coll string) ([]live.Record, error), tabs, cols, recs []live.Record) (func(d map[string]json.RawMessage) bool, error) {
	if !slices.ContainsFunc(recs, func(r live.Record) bool { return ranged[r.Coll] && !r.Deleted }) {
		return nil, nil
	}
	rows, err := read("rows")
	if err != nil {
		return nil, err
	}
	g := Load(slices.Concat(tabs, cols, rows))
	return func(d map[string]json.RawMessage) bool {
		toks, err := lex("="+str(d["range"]), true)
		if err != nil || len(toks) == 0 || toks[0].kind != tRef {
			return false
		}
		_, ok := g.resolve(str(d["tab"]), toks[0].ref)
		return ok
	}, nil
}
