package db

import (
	"encoding/json"
	"slices"

	"teampages/internal/live"
)

// shownRecords hides the values of deleted properties, filters on them, and the text of deleted rows.
func shownRecords(read func(coll string) ([]live.Record, error), recs []live.Record) ([]live.Record, error) {
	ids := func(coll string) (map[string]bool, error) {
		rs, err := read(coll)
		m := make(map[string]bool, len(rs))
		for _, r := range rs {
			m[r.ID] = true
		}
		return m, err
	}
	props, err := ids("props")
	if err != nil {
		return nil, err
	}
	props[TitleProp] = true
	var rows map[string]bool
	if slices.ContainsFunc(recs, func(r live.Record) bool { return r.Coll == "body" }) {
		if rows, err = ids("rows"); err != nil {
			return nil, err
		}
	}
	return live.EditShown(recs, func(r live.Record, d map[string]json.RawMessage) (keep, changed bool) {
		switch r.Coll {
		case "body":
			return rows[str(d["row"])], false
		case "rows":
			for f := range d {
				if f != "at" && !props[f] {
					delete(d, f)
					changed = true
				}
			}
		case "views":
			var filters []map[string]json.RawMessage
			if json.Unmarshal(d["filters"], &filters) != nil {
				return true, false
			}
			kept := slices.DeleteFunc(slices.Clone(filters), func(f map[string]json.RawMessage) bool { return !props[str(f["prop"])] })
			if len(kept) == len(filters) {
				return true, false
			}
			raw, err := json.Marshal(kept)
			d["filters"] = raw
			return err == nil, true
		}
		return true, changed
	})
}

// reveals counts a new property too: its values may have outlived the record of its deletion.
func reveals(w live.Written) bool {
	return w.Coll == "props" && w.Old == nil && w.New != nil || w.Coll == "rows" && w.Returned()
}
