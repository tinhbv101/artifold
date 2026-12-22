package db

import (
	"encoding/json"
	"slices"

	"teampages/internal/live"
)

// CheckDeps refuses a batch that leaves rows waiting for each other in a circle through a relation some view uses as
// dependencies. It reads only when the batch writes such a relation or a view's dependency setting.
func CheckDeps(read func(coll string) ([]live.Record, error), ops []live.Op) error {
	writes := func(coll, field string) bool {
		return slices.ContainsFunc(ops, func(o live.Op) bool {
			_, patched := o.Fields[field]
			return o.Coll == coll && (o.Op == "set" || o.Op == "patch" && patched)
		})
	}
	if !slices.ContainsFunc(ops, func(o live.Op) bool { return (o.Coll == "rows" || o.Coll == "views") && o.Op != "delete" }) {
		return nil
	}
	views, err := read("views")
	if err != nil {
		return err
	}
	viewsChanged := writes("views", "deps")
	var props []string
	for _, r := range views {
		var v View
		if r.Deleted || json.Unmarshal(r.Data, &v) != nil || v.Deps == "" || slices.Contains(props, v.Deps) {
			continue
		}
		if viewsChanged || writes("rows", v.Deps) {
			props = append(props, v.Deps)
		}
	}
	if len(props) == 0 {
		return nil
	}
	rows, err := read("rows")
	if err != nil {
		return err
	}
	for _, prop := range props {
		graph := map[string][]string{}
		for _, r := range rows {
			var vals map[string]json.RawMessage
			if !r.Deleted && json.Unmarshal(r.Data, &vals) == nil {
				graph[r.ID] = ids(vals[prop])
			}
		}
		if id := live.CycleAt(graph); id != "" {
			return &live.RefusedError{IDs: []string{id}, Reason: "phụ thuộc tạo thành vòng lặp"}
		}
	}
	return nil
}
