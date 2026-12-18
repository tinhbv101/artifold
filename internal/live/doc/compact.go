package doc

import (
	"context"
	"encoding/json"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

// Compact re-keys a document's blocks once an order key has grown long, while no editor has it open.
func Compact(ctx context.Context, srv *live.Server, pageID string, _ time.Time) (int64, error) {
	return srv.EditAsSystem(ctx, pageID, Kind.Name, MaxRecords+1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		if len(srv.Editors(pageID)) > 0 {
			return nil, nil
		}
		return rekeyOps(recs), nil
	})
}

func rekeyOps(recs []live.Record) []live.Op {
	blocks := Load(recs).Blocks()
	long := false
	for _, b := range blocks {
		long = long || sheet.NeedsRekey(b.At)
	}
	if !long {
		return nil
	}
	var ops []live.Op
	for i, k := range sheet.Rekey(len(blocks)) {
		if k != blocks[i].At {
			at, _ := json.Marshal(k)
			ops = append(ops, live.Op{Op: "patch", Coll: "blocks", ID: blocks[i].ID, Fields: map[string]json.RawMessage{"at": at}})
		}
	}
	return ops
}
