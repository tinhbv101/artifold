package tasks

import (
	"encoding/json"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

var copyRules = &live.CopyRules{
	Takes:  allowed,
	Leaves: []string{"comments"},
	Clean:  cleanCopy,
}

// cleanCopy settles suggestions in descriptions as not accepted, takes other people off the cards and stops a finished card from repeating, or the copy would add its next one by itself.
func cleanCopy(c live.Copying, recs []live.Record) ([]live.Record, error) {
	done := map[string]bool{}
	for _, col := range Load(recs).columns {
		done[col.ID] = col.IsDone()
	}
	return live.EditRecords(recs, func(r live.Record, d map[string]json.RawMessage) (bool, error) {
		if r.Coll != "cards" {
			return true, nil
		}
		if done[str(d["column"])] {
			delete(d, "recur")
		}
		var desc []doc.Run
		if json.Unmarshal(d["desc"], &desc) == nil {
			raw, err := doc.Marshal(append([]doc.Run{}, doc.BaseRuns(desc)...))
			if err != nil {
				return false, err
			}
			d["desc"] = raw
		}
		if d["assignees"] == nil {
			return true, nil
		}
		var ids []int64
		_ = json.Unmarshal(d["assignees"], &ids)
		delete(d, "assignees")
		for _, id := range ids {
			if c.Keeps(id) {
				raw, err := doc.Marshal([]int64{id})
				d["assignees"] = raw
				return err == nil, err
			}
		}
		return true, nil
	})
}
