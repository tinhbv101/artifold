package doc

import (
	"encoding/json"
	"errors"
	"slices"
	"strconv"

	"teampages/internal/live"
)

var draftRules = &live.DraftRules{Coll: "blocks", Clean: cleanDraft, Check: checkDraft, Merge: MergeDraft, Held: heldPolls}

var errDraftSuggestion = errors.New("bản nháp không nhận đề xuất; hãy sửa trực tiếp")

func cleanDraft(r live.Record) live.Record {
	b, ok := decodeBlock(r.Data)
	if !ok || !slices.ContainsFunc(b.Runs, func(x Run) bool { return x.S != "" }) {
		return r
	}
	b.Runs = BaseRuns(b.Runs)
	if data, err := Marshal(b); err == nil {
		r.Data = data
	}
	return r
}

func checkDraft(d map[string]json.RawMessage) error {
	if hasSuggestion(rawRuns(d["runs"])) {
		return errDraftSuggestion
	}
	return nil
}

func rawRuns(raw json.RawMessage) []map[string]json.RawMessage {
	var runs []map[string]json.RawMessage
	_ = json.Unmarshal(raw, &runs)
	return runs
}

func decodeBlock(data json.RawMessage) (Block, bool) {
	var b Block
	return b, json.Unmarshal(data, &b) == nil
}

func blockMap(recs []live.Record) map[string]Block {
	out := map[string]Block{}
	for _, r := range recs {
		if r.Coll != "blocks" || r.Deleted {
			continue
		}
		if b, ok := decodeBlock(r.Data); ok {
			b.ID = r.ID
			out[r.ID] = b
		}
	}
	return out
}

func content(b Block) string {
	b.ID, b.At = "", ""
	b.Runs = BaseRuns(b.Runs)
	data, _ := Marshal(b)
	return string(data)
}

func preview(b Block) string {
	if b.Type == "image" {
		return b.Alt
	}
	parts := []string{PlainText(BaseRuns(b.Runs))}
	for _, row := range b.Rows {
		for _, c := range row {
			parts = append(parts, PlainText(c))
		}
	}
	return live.JoinText(parts)
}

type style struct {
	name string
	get  func(Block) string
	copy func(to *Block, from Block)
}

var styles = []style{
	{"tone", func(b Block) string { return b.Tone }, func(to *Block, from Block) { to.Tone = from.Tone }},
	{"lang", func(b Block) string { return b.Lang }, func(to *Block, from Block) { to.Lang = from.Lang }},
	{"fold", func(b Block) string { return b.Fold }, func(to *Block, from Block) { to.Fold = from.Fold }},
	{"who", func(b Block) string {
		if b.Who == 0 {
			return ""
		}
		return strconv.FormatInt(b.Who, 10)
	}, func(to *Block, from Block) { to.Who = from.Who }},
	{"due", func(b Block) string { return b.Due }, func(to *Block, from Block) { to.Due = from.Due }},
	{"status", func(b Block) string { return b.Status }, func(to *Block, from Block) { to.Status = from.Status }},
	{"newer", func(b Block) string { return b.Newer }, func(to *Block, from Block) { to.Newer = from.Newer }},
	{"poll", func(b Block) string {
		if b.Poll == nil {
			return ""
		}
		data, _ := Marshal(b.Poll)
		return string(data)
	}, func(to *Block, from Block) { to.Poll = from.Poll }},
}

func styleDiff(a, b Block) (inA, inB map[string]string) {
	inA, inB = map[string]string{}, map[string]string{}
	for _, f := range styles {
		if x, y := f.get(a), f.get(b); x != y {
			inA[f.name], inB[f.name] = x, y
		}
	}
	return inA, inB
}

func hasPending(b Block) bool {
	return slices.ContainsFunc(b.Runs, func(r Run) bool { return r.S != "" })
}

type merger struct {
	out   live.DraftMerge
	taken map[string]bool
}

func (m *merger) set(id string, b Block) error {
	if b.Poll != nil {
		b.Runs = b.Poll.Runs()
	}
	data, err := Marshal(b)
	if err != nil {
		return err
	}
	m.out.Ops = append(m.out.Ops, live.Op{Op: "set", Coll: "blocks", ID: id, Data: data})
	return nil
}

func (m *merger) move(id, at string) error {
	raw, err := json.Marshal(at)
	if err != nil {
		return err
	}
	m.out.Ops = append(m.out.Ops, live.Op{Op: "patch", Coll: "blocks", ID: id, Fields: map[string]json.RawMessage{"at": raw}})
	return nil
}

func (m *merger) overwrite(id string, b Block, theirs Block) error {
	if hasPending(theirs) {
		m.out.Dropped = append(m.out.Dropped, id)
	}
	return m.set(id, b)
}

func (m *merger) remove(id string, theirs Block) {
	if hasPending(theirs) {
		m.out.Dropped = append(m.out.Dropped, id)
	}
	m.out.Ops = append(m.out.Ops, live.Op{Op: "delete", Coll: "blocks", ID: id})
}

func (m *merger) freshID(id string) string {
	for n := 1; ; n++ {
		c := id
		suffix := "~" + strconv.Itoa(n)
		if len(c)+len(suffix) > 40 {
			c = c[:40-len(suffix)]
		}
		if c += suffix; !m.taken[c] {
			m.taken[c] = true
			return c
		}
	}
}

// MergeDraft is the doc's three-way merge of a draft (ours) into the live blocks (theirs) from the draft's start (base):
// content and position merge separately per block, and a block changed differently on both sides is a conflict unless picks resolves it.
func MergeDraft(base, ours, theirs []live.Record, picks map[string]live.DraftPick) (live.DraftMerge, error) {
	b, o, t := blockMap(base), blockMap(ours), blockMap(theirs)
	m := &merger{taken: map[string]bool{}}
	var ids []string
	for _, src := range []map[string]Block{b, o, t} {
		for id := range src {
			if !m.taken[id] {
				m.taken[id] = true
				ids = append(ids, id)
			}
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		if err := m.one(id, b, o, t, picks[id]); err != nil {
			return live.DraftMerge{}, err
		}
	}
	return m.out, nil
}

func (m *merger) one(id string, base, ours, theirs map[string]Block, pick live.DraftPick) error {
	bb, inB := base[id]
	ob, inO := ours[id]
	tb, inT := theirs[id]
	switch {
	case !inO:
		if inB && inT && content(tb) != content(bb) {
			return m.conflict(id, "deleted_in_draft", bb, ob, tb, pick)
		}
		if inB && inT {
			m.remove(id, tb)
		}
	case !inB && !inT:
		return m.set(id, ob)
	case !inB:
		if content(ob) != content(tb) {
			return m.set(m.freshID(id), ob)
		}
	case !inT:
		if content(ob) != content(bb) {
			return m.conflict(id, "deleted_in_doc", bb, ob, tb, pick)
		}
	default:
		oc, tc := content(ob) != content(bb), content(tb) != content(bb)
		at := mergedAt(bb, ob, tb)
		switch {
		case oc && !tc:
			ob.At = at
			return m.overwrite(id, ob, tb)
		case oc && content(ob) != content(tb):
			if both, ok := mergeApart(bb, ob, tb); ok && pick == (live.DraftPick{}) {
				both.At = at
				return m.set(id, both)
			}
			return m.conflict(id, "edit", bb, ob, tb, pick)
		case at != tb.At:
			return m.move(id, at)
		}
	}
	return nil
}

// mergeApart merges a block whose text both sides changed in places that neither overlap nor touch, with no suggestion pending.
func mergeApart(base, ours, theirs Block) (Block, bool) {
	frame := func(b Block) string {
		b.Runs, b.Rows = nil, nil
		for _, f := range styles {
			f.copy(&b, Block{})
		}
		return content(b)
	}
	if hasPending(theirs) || frame(base) != frame(ours) || frame(base) != frame(theirs) {
		return Block{}, false
	}
	left, out := mergeSteps, theirs
	var ok bool
	for _, f := range styles {
		b, o, t := f.get(base), f.get(ours), f.get(theirs)
		if o != b && t != b && o != t {
			return Block{}, false
		}
		if o != b {
			f.copy(&out, ours)
		}
	}
	if out.Runs, ok = mergeRunsApart(base.Runs, ours.Runs, theirs.Runs, &left); !ok {
		return Block{}, false
	}
	out.Rows = nil
	for i, r := range base.Rows {
		if len(ours.Rows) != len(base.Rows) || len(theirs.Rows) != len(base.Rows) || len(ours.Rows[i]) != len(r) || len(theirs.Rows[i]) != len(r) {
			return Block{}, false
		}
		line := make([][]Run, len(r))
		for j, c := range r {
			if line[j], ok = mergeRunsApart(c, ours.Rows[i][j], theirs.Rows[i][j], &left); !ok {
				return Block{}, false
			}
		}
		out.Rows = append(out.Rows, line)
	}
	return out, true
}

func mergeRunsApart(base, ours, theirs []Run, left *int) ([]Run, bool) {
	b, o, t := atomsOf(base), atomsOf(ours), atomsOf(theirs)
	if sameRuns(ours, theirs) {
		return theirs, true
	}
	mo, mt := matchWords(b, o, left), matchWords(b, t, left)
	if *left <= 0 {
		return nil, false
	}
	mine, other := touched(b, o, mo.m), touched(b, t, mt.m)
	for i := range mine {
		if mine[i] && other[i] {
			return nil, false
		}
	}
	return weaveAtoms(b, o, t, mo, mt), true
}

// touched marks the gaps between the characters of base that a change of side reaches.
func touched(base, side []atom, m []int) []bool {
	gaps, next := make([]bool, len(base)+1), 0
	for i, j := range append(slices.Clone(m), len(side)) {
		if j < 0 {
			gaps[i], gaps[i+1] = true, true
			continue
		}
		gaps[i] = gaps[i] || j > next
		if i < len(base) && !sameMark(*base[i].f, *side[j].f) {
			gaps[i], gaps[i+1] = true, true
		}
		next = j + 1
	}
	return gaps
}

func (m *merger) conflict(id, kind string, bb, ob, tb Block, pick live.DraftPick) error {
	if pick.Text != nil && ob.Poll == nil && tb.Poll == nil && textTypes[firstType(ob, tb)] {
		nb := ob
		if kind == "deleted_in_draft" {
			nb = tb
		}
		nb.Runs = nil
		if *pick.Text != "" {
			nb.Runs = []Run{{T: *pick.Text}}
		}
		if kind == "edit" {
			nb.At = tb.At
		}
		return m.overwrite(id, nb, tb)
	}
	switch {
	case pick.Pick == "theirs":
		return nil
	case pick.Pick == "ours" && kind == "deleted_in_draft":
		m.remove(id, tb)
		return nil
	case pick.Pick == "ours" && kind == "deleted_in_doc":
		return m.set(id, ob)
	case pick.Pick == "ours":
		ob.At = mergedAt(bb, ob, tb)
		return m.overwrite(id, ob, tb)
	}
	oursStyle, theirsStyle := styleDiff(ob, tb)
	m.out.Conflicts = append(m.out.Conflicts, live.DraftConflict{ID: id, Kind: kind, Type: firstType(ob, tb),
		Base: preview(bb), Ours: preview(ob), Theirs: preview(tb), OursStyle: oursStyle, TheirsStyle: theirsStyle})
	return nil
}

func mergedAt(bb, ob, tb Block) string {
	if ob.At != bb.At && tb.At == bb.At {
		return ob.At
	}
	return tb.At
}

func firstType(a, b Block) string {
	if a.Type != "" {
		return a.Type
	}
	return b.Type
}
