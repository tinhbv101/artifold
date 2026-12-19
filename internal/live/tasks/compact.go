package tasks

import (
	"context"
	"encoding/json"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

// Compact re-keys columns and each column's cards once an order key has grown long, while no editor has the board open.
func Compact(ctx context.Context, srv *live.Server, pageID string, _ time.Time) (int64, error) {
	return srv.EditAsSystem(ctx, pageID, Kind.Name, MaxRecords+1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		if len(srv.Editors(pageID)) > 0 {
			return nil, nil
		}
		return rekeyOps(recs), nil
	})
}

type keyed struct{ coll, id, at string }

func rekeyOps(recs []live.Record) []live.Op {
	b := Load(recs)
	groups := [][]keyed{{}}
	for _, c := range b.columns {
		groups[0] = append(groups[0], keyed{"columns", c.ID, c.At})
		var cards []keyed
		for _, k := range b.cards[c.ID] {
			cards = append(cards, keyed{"cards", k.ID, k.At})
		}
		groups = append(groups, cards)
	}
	var ops []live.Op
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
