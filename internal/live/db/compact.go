package db

import (
	"context"
	"encoding/json"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

// Compact drops body blocks and comments of deleted rows and re-keys long order keys, while no editor has the page open.
func Compact(ctx context.Context, srv *live.Server, pageID string, _ time.Time) (int64, error) {
	return srv.EditAsSystem(ctx, pageID, Kind.Name, MaxRecords+1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		if len(srv.Editors(pageID)) > 0 {
			return nil, nil
		}
		return compactOps(recs), nil
	})
}

type keyed struct{ coll, id, at string }

func compactOps(recs []live.Record) []live.Op {
	d := Load(recs)
	alive := map[string]bool{}
	for _, r := range d.rows {
		alive[r.ID] = true
	}
	var ops []live.Op
	for _, r := range recs {
		if r.Deleted || (r.Coll != "body" && r.Coll != "comments") {
			continue
		}
		var ref struct{ Row string }
		if json.Unmarshal(r.Data, &ref) == nil && !alive[ref.Row] {
			ops = append(ops, live.Op{Op: "delete", Coll: r.Coll, ID: r.ID})
		}
	}
	groups := [][]keyed{{}, {}, {}}
	for _, p := range d.props {
		groups[0] = append(groups[0], keyed{"props", p.ID, p.At})
	}
	for _, r := range d.rows {
		groups[1] = append(groups[1], keyed{"rows", r.ID, r.At})
		var body []keyed
		for _, b := range d.body[r.ID] {
			body = append(body, keyed{"body", b.ID, b.At})
		}
		groups = append(groups, body)
	}
	for _, v := range d.views {
		groups[2] = append(groups[2], keyed{"views", v.ID, v.At})
	}
	for _, g := range groups {
		ops = append(ops, rekeyGroup(g)...)
	}
	return ops
}

func rekeyGroup(g []keyed) []live.Op {
	long := false
	for _, k := range g {
		long = long || sheet.NeedsRekey(k.at)
	}
	if !long {
		return nil
	}
	var ops []live.Op
	for i, k := range sheet.Rekey(len(g)) {
		if k != g[i].at {
			at, _ := json.Marshal(k)
			ops = append(ops, live.Op{Op: "patch", Coll: g[i].coll, ID: g[i].id, Fields: map[string]json.RawMessage{"at": at}})
		}
	}
	return ops
}
