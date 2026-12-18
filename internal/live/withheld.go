package live

func (k Kind) publicView(recs []Record) []Record {
	recs = k.public(recs)
	if k.Withheld == nil {
		return recs
	}
	out := make([]Record, 0, len(recs))
	for _, r := range recs {
		if !k.Withheld(r) {
			out = append(out, r)
		}
	}
	return out
}

func (k Kind) publicBatch(recs []Record) []Record {
	recs = k.public(recs)
	if k.Withheld == nil {
		return recs
	}
	out := make([]Record, len(recs))
	for i, r := range recs {
		out[i] = r
		if k.Withheld(r) {
			out[i] = Record{Coll: r.Coll, ID: r.ID, Seq: r.Seq, Deleted: true}
		}
	}
	return out
}
