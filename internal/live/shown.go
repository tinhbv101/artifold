package live

import (
	"context"
	"encoding/json"
	"slices"
)

// Tombstone is what a viewer gets of a record withheld from them: only that it is not there.
func Tombstone(r Record) Record { return Record{Coll: r.Coll, ID: r.ID, Seq: r.Seq, Deleted: true} }

// EditShown runs edit on the object of every record still there. A record edit does not keep, or that is no object, becomes a Tombstone;
// one it does not change stays as stored.
func EditShown(recs []Record, edit func(r Record, d map[string]json.RawMessage) (keep, changed bool)) ([]Record, error) {
	out := slices.Clone(recs)
	for i, r := range out {
		if r.Deleted {
			continue
		}
		d, ok := parseObject(r.Data)
		keep, changed := false, false
		if ok {
			keep, changed = edit(r, d)
		}
		switch {
		case !keep:
			out[i] = Tombstone(r)
		case changed:
			raw, err := marshal(d)
			if err != nil {
				return nil, err
			}
			out[i].Data = raw
		}
	}
	return out, nil
}

// ShownOf is a full snapshot without what deleted records leave behind.
func (k Kind) ShownOf(recs []Record) ([]Record, error) {
	if k.Shown == nil {
		return recs, nil
	}
	out, err := k.Shown(func(coll string) ([]Record, error) {
		var in []Record
		for _, r := range recs {
			if r.Coll == coll && !r.Deleted {
				in = append(in, r)
			}
		}
		return in, nil
	}, recs)
	return slices.DeleteFunc(out, func(r Record) bool { return r.Deleted }), err
}

// shownBatch is what public viewers get of a stored batch before publicBatch: the whole page when the batch reveals records they never
// got. The caller holds writeMu.
func (s *Server) shownBatch(pageID string, k Kind, res Result) ([]Record, error) {
	if k.Shown == nil {
		return res.Applied, nil
	}
	ctx, recs := context.Background(), res.Applied
	if res.reveals {
		_, all, err := s.store.Snapshot(ctx, pageID)
		if err != nil {
			return nil, err
		}
		recs = append(all, slices.DeleteFunc(slices.Clone(res.Applied), func(r Record) bool { return !r.Deleted })...)
	} else if len(res.beside) > 0 && s.hub.HasPublic(pageID) {
		recs = slices.Clone(res.Applied)
		for _, coll := range slices.Compact(slices.Sorted(slices.Values(res.beside))) {
			more, err := s.store.collection(ctx, pageID, coll)
			if err != nil {
				return nil, err
			}
			recs = append(recs, slices.DeleteFunc(more, func(r Record) bool {
				return slices.ContainsFunc(res.Applied, func(a Record) bool { return a.Coll == r.Coll && a.ID == r.ID })
			})...)
		}
	}
	return k.Shown(func(coll string) ([]Record, error) { return s.store.collection(ctx, pageID, coll) }, recs)
}

// Written is a record as a batch found and left it; Old and New are nil when it is missing or deleted.
type Written struct {
	Coll     string
	Old, New json.RawMessage
	Existed  bool // it was stored before, if only as deleted
}

// Returned reports whether a record that was deleted or marked gone is back.
func (w Written) Returned() bool {
	return w.Existed && w.New != nil && !marked(w.New) && (w.Old == nil || marked(w.Old))
}

// Placed reports whether the record came, went or stands elsewhere in its order.
func (w Written) Placed() bool {
	was, _ := parseObject(w.Old)
	is, _ := parseObject(w.New)
	return (w.Old == nil) != (w.New == nil) || string(was["at"]) != string(is["at"]) || string(was["gone"]) != string(is["gone"])
}

func marked(data json.RawMessage) bool {
	d, _ := parseObject(data)
	return string(d["gone"]) == "1"
}
