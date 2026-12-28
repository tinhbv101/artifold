package doc

import (
	"encoding/json"

	"teampages/internal/live"
)

var copyRules = &live.CopyRules{
	Takes: map[string][]string{"blocks": {"at", "type", "level", "runs", "checked", "rows", "src", "alt", "page", "chart", "block",
		"tone", "lang", "fold", "who", "due", "status", "newer", "poll"}},
	Leaves: []string{"comments"},
	Clean:  cleanCopy,
}

// cleanCopy settles pending suggestions as not accepted, takes other people off tasks and opens a poll whose time had passed.
func cleanCopy(c live.Copying, recs []live.Record) ([]live.Record, error) {
	return live.EditRecords(recs, func(_ live.Record, d map[string]json.RawMessage) (bool, error) {
		var who int64
		if _ = json.Unmarshal(d["who"], &who); !c.Keeps(who) {
			delete(d, "who")
		}
		var runs []Run
		var err error
		if json.Unmarshal(d["runs"], &runs) == nil && runs != nil {
			if d["runs"], err = Marshal(append([]Run{}, BaseRuns(runs)...)); err != nil {
				return false, err
			}
		}
		if d["poll"] == nil {
			return true, nil
		}
		p, err := decodePoll(d["poll"])
		if err != nil || !p.closed(c.Now) {
			return err == nil, err
		}
		p.Close = 0
		d["poll"], err = Marshal(p)
		return true, err
	})
}
