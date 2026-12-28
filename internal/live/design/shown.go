package design

import (
	"encoding/json"
	"slices"

	"teampages/internal/live"
)

// shownRecords hides deleted artboards with their html, their comments and their place in the order.
func shownRecords(read func(coll string) ([]live.Record, error), recs []live.Record) ([]live.Record, error) {
	boards, err := read("artboards")
	if err != nil {
		return nil, err
	}
	on := map[string]bool{}
	for _, r := range boards {
		var d map[string]json.RawMessage
		on[r.ID] = json.Unmarshal(r.Data, &d) == nil && !isOne(d["gone"])
	}
	out := slices.Clone(recs)
	for i, r := range out {
		switch {
		case r.Deleted:
		case (r.Coll == "artboards" || r.Coll == "html") && !on[r.ID]:
			out[i] = live.Tombstone(r)
		case r.Coll == "comments":
			var d map[string]json.RawMessage
			if json.Unmarshal(r.Data, &d) != nil || !on[str(d["board"])] {
				out[i] = live.Tombstone(r)
			}
		case r.Coll == "meta":
			one, err := live.EditShown(out[i:i+1], func(_ live.Record, d map[string]json.RawMessage) (keep, changed bool) {
				var order []string
				if json.Unmarshal(d["order"], &order) != nil {
					return true, false
				}
				raw, err := json.Marshal(slices.DeleteFunc(order, func(id string) bool { return !on[id] }))
				d["order"] = raw
				return err == nil, true
			})
			if err != nil {
				return nil, err
			}
			out[i] = one[0]
		}
	}
	return out, nil
}

func reveals(w live.Written) bool { return w.Coll == "artboards" && w.Returned() }
