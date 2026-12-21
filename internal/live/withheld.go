package live

func (k Kind) publicView(recs []Record) []Record {
	recs = k.public(recs)
	if k.Withheld == nil && k.PublicRecord == nil {
		return recs
	}
	out := make([]Record, 0, len(recs))
	for _, r := range recs {
		if k.Withheld == nil || !k.Withheld(r) {
			out = append(out, k.publicRecord(r))
		}
	}
	return out
}

func (k Kind) publicBatch(recs []Record) []Record {
	recs = k.public(recs)
	if k.Withheld == nil && k.PublicRecord == nil {
		return recs
	}
	out := make([]Record, len(recs))
	for i, r := range recs {
		out[i] = k.publicRecord(r)
		if k.Withheld != nil && k.Withheld(r) {
			out[i] = Record{Coll: r.Coll, ID: r.ID, Seq: r.Seq, Deleted: true}
		}
	}
	return out
}

func (k Kind) publicRecord(r Record) Record {
	if k.PublicRecord == nil || r.Deleted {
		return r
	}
	return k.PublicRecord(r)
}
