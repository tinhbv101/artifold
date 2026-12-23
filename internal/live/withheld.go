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

// streamView is publicView with what only the public stream leaves out.
func (k Kind) streamView(recs []Record) []Record {
	recs = k.publicView(recs)
	if k.PublicStream == nil {
		return recs
	}
	out := make([]Record, len(recs))
	for i, r := range recs {
		out[i] = k.streamed(r)
	}
	return out
}

func (k Kind) streamed(r Record) Record {
	if k.PublicStream == nil || r.Deleted {
		return r
	}
	return k.PublicStream(r)
}

func (k Kind) publicBatch(recs []Record) []Record {
	recs = k.public(recs)
	if k.Withheld == nil && k.PublicRecord == nil && k.PublicStream == nil {
		return recs
	}
	out := make([]Record, len(recs))
	for i, r := range recs {
		out[i] = k.streamed(k.publicRecord(r))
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
