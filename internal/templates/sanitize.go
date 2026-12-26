package templates

import (
	"encoding/json"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/tasks"
)

// unbound drops what ties records to people or opens the page to others: assignees, person values, pending suggestions, the public, closed and files switches of a form, and dashboard public data and card binders.
func unbound(kind string, recs []live.Record) ([]live.Record, error) {
	out := make([]live.Record, 0, len(recs))
	for _, r := range recs {
		drop := dropFields(kind, r.Coll)
		if drop == nil {
			out = append(out, r)
			continue
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(r.Data, &m); err != nil {
			return nil, err
		}
		drop(m)
		data, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		r.Data = data
		out = append(out, r)
	}
	return out, nil
}

func dropFields(kind, coll string) func(map[string]json.RawMessage) {
	switch {
	case kind == tasks.Kind.Name && coll == "cards":
		return func(m map[string]json.RawMessage) { delete(m, "assignees") }
	case kind == form.Kind.Name && coll == "settings":
		return func(m map[string]json.RawMessage) { delete(m, "public"); delete(m, "closed"); delete(m, "files") }
	case kind == livedb.Kind.Name && coll == "rows":
		return dropPeople
	case kind == dashboard.Kind.Name && coll == "settings":
		return func(m map[string]json.RawMessage) { delete(m, "public") }
	case kind == dashboard.Kind.Name && coll == "cards":
		return func(m map[string]json.RawMessage) { delete(m, "by") }
	case kind == doc.Kind.Name && coll == "blocks":
		return ownBlock
	}
	return nil
}

func dropPeople(m map[string]json.RawMessage) {
	for k, v := range m {
		var ids []int64
		if k != "at" && json.Unmarshal(v, &ids) == nil && len(ids) > 0 {
			delete(m, k)
		}
	}
}

func ownBlock(m map[string]json.RawMessage) {
	delete(m, "who")
	var runs []doc.Run
	if json.Unmarshal(m["runs"], &runs) != nil || runs == nil {
		return
	}
	if b, err := json.Marshal(doc.BaseRuns(runs)); err == nil {
		m["runs"] = b
	}
}
