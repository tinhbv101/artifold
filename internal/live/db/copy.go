package db

import (
	"encoding/json"
	"slices"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

var copyRules = &live.CopyRules{
	Takes: map[string][]string{"props": propFields, "rows": nil, "views": viewFields,
		"body": {"row", "at", "type", "level", "runs", "checked", "rows", "src", "alt", "page", "chart", "block", "tone", "lang", "fold"}},
	Leaves: []string{"comments"},
	Clean:  cleanCopy,
}

// cleanCopy drops values of deleted properties and filters on them, the text of deleted rows, and people other than whoever copies and keeps their own.
func cleanCopy(c live.Copying, recs []live.Record) ([]live.Record, error) {
	types, rows := map[string]string{}, map[string]bool{}
	for _, r := range recs {
		var d struct{ Type string }
		switch r.Coll {
		case "props":
			_ = json.Unmarshal(r.Data, &d)
			types[r.ID] = d.Type
		case "rows":
			rows[r.ID] = true
		}
	}
	return live.EditRecords(recs, func(r live.Record, d map[string]json.RawMessage) (bool, error) {
		switch r.Coll {
		case "rows":
			return true, ownValues(c, types, d)
		case "body":
			return rows[str(d["row"])], nil
		case "views":
			return true, ownFilters(c, types, d)
		}
		return true, nil
	})
}

func ownValues(c live.Copying, types map[string]string, d map[string]json.RawMessage) error {
	for f, raw := range d {
		if f == "at" || f == TitleProp {
			continue
		}
		var people []int64
		named := json.Unmarshal(raw, &people) == nil && len(people) > 0
		if types[f] != "" && !named {
			continue
		}
		delete(d, f)
		if types[f] == "person" && slices.ContainsFunc(people, c.Keeps) {
			mine, err := doc.Marshal([]int64{c.By})
			if err != nil {
				return err
			}
			d[f] = mine
		}
	}
	return nil
}

func ownFilters(c live.Copying, types map[string]string, d map[string]json.RawMessage) error {
	var filters []map[string]json.RawMessage
	if json.Unmarshal(d["filters"], &filters) != nil {
		return nil
	}
	kept := slices.DeleteFunc(filters, func(f map[string]json.RawMessage) bool {
		var uid json.Number
		_ = json.Unmarshal(f["val"], &uid)
		id, _ := uid.Int64()
		prop := str(f["prop"])
		gone := types[prop] == "" && prop != TitleProp
		return gone || types[prop] == "person" && f["val"] != nil && !c.Keeps(id)
	})
	raw, err := doc.Marshal(kept)
	d["filters"] = raw
	return err
}
