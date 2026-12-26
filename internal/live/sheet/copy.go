package sheet

import (
	"encoding/json"
	"maps"
	"math"
	"slices"

	"teampages/internal/live"
)

var copyRules = &live.CopyRules{
	Takes: map[string][]string{"meta": {"v", "title", "tabs", "tz"}, "tabs": {"name", "frozen", "gone"}, "cols": {"tab", "at", "w", "gone"}, "rows": nil,
		"charts": fieldsOf(chartKeys), "validations": fieldsOf(listKeys), "condfmts": fieldsOf(condFmtKeys), "names": fieldsOf(nameKeys), "pivots": fieldsOf(pivotKeys)},
	Leaves: []string{"protections"},
	Clean:  cleanCopy,
}

func fieldsOf(keys map[string]bool) []string { return slices.Collect(maps.Keys(keys)) }

// cleanCopy drops deleted tabs, rows, columns and objects with their contents. A deleted row or column that a formula or
// a range still ends on stays as an empty mark, so the range covers the same cells.
func cleanCopy(_ live.Copying, recs []live.Record) ([]live.Record, error) {
	tabs := map[string]bool{}
	for _, r := range recs {
		if r.Coll == "tabs" && !decode(r).gone {
			tabs[r.ID] = true
		}
	}
	refs := map[string]bool{}
	kept, err := live.EditRecords(recs, func(r live.Record, d map[string]json.RawMessage) (bool, error) {
		_, object := objectCaps[r.Coll]
		switch {
		case r.Coll == "tabs":
			return tabs[r.ID], nil
		case r.Coll == "meta":
			var ids []string
			_ = json.Unmarshal(d["tabs"], &ids)
			d["tabs"] = js(slices.DeleteFunc(append([]string{}, ids...), func(id string) bool { return !tabs[id] }))
			return true, nil
		case !tabs[str(d["tab"])] || object && isOne(d["gone"]):
			return false, nil
		case object:
			objectRefs(d, refs)
		}
		return true, nil
	})
	if err != nil {
		return nil, err
	}
	return live.Without(kept, compactOps(kept, math.MaxInt64, false, refs))
}
