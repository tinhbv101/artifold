package live

import (
	"encoding/json"
	"slices"
)

var boardCopy = &CopyRules{
	Takes:  map[string][]string{"meta": {"v", "title", "order", "present"}, "elements": nil},
	Leaves: []string{"comments", "retro", "votes"},
	Clean:  cleanBoard,
}

// cleanBoard drops the notes other people still hide, what hangs on them and their place in the order; one's own hidden note is shown.
func cleanBoard(c Copying, recs []Record) ([]Record, error) {
	gone := map[string]bool{}
	for _, r := range recs {
		if !hiddenElement(r) {
			continue
		}
		d, _ := parseObject(r.Data)
		if by, ok := wholeNumber(d["hidden"]); !ok || by != c.By {
			gone[r.ID] = true
		}
	}
	return EditRecords(recs, func(r Record, d map[string]json.RawMessage) (bool, error) {
		if r.Coll == "meta" {
			return true, dropIDs(d, gone, "order", "present")
		}
		delete(d, "hidden")
		return !gone[r.ID] && !gone[text(d["from"])] && !gone[text(d["to"])], nil
	})
}

func dropIDs(d map[string]json.RawMessage, gone map[string]bool, fields ...string) error {
	for _, f := range fields {
		var ids []string
		if d[f] == nil || json.Unmarshal(d[f], &ids) != nil {
			continue
		}
		raw, err := marshal(slices.DeleteFunc(ids, func(id string) bool { return gone[id] }))
		if err != nil {
			return err
		}
		d[f] = raw
	}
	return nil
}
