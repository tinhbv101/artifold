package doc

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"unicode/utf8"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

// runCost is what a run counts for beside its text when a batch reads it to follow moves.
const runCost = 64

// maxFamily is how many blocks one block's text is followed into, and through how many joins.
const maxFamily = 8

// seamAtoms is how many characters on each side of a join are kept to tell its place from others like it.
const seamAtoms = 500

var errNotText = errors.New("chỉ tách hoặc nối được khối chữ")

func length(atoms []atom) int {
	n := 0
	for _, a := range atoms {
		n += utf8.RuneCountInString(a.t)
	}
	return n
}

func textLength(runs []Run) int {
	n := 0
	for _, r := range runs {
		n += utf8.RuneCountInString(r.T)
	}
	return n
}

func concat(parts ...[]Run) []Run { return joinRuns(slices.Concat(parts...)) }

// cutAt returns the atoms of cur and the index the place offset code points into base is at in them.
func cutAt(base, cur []Run, offset int, left *int) ([]atom, int) {
	c, cuts := cutsAt(base, cur, []int{offset}, left)
	return c, cuts[0]
}

// cutsAt does the same for several rising offsets; text typed right at one stays before it, and what replaced the text after it comes after it.
func cutsAt(base, cur []Run, offsets []int, left *int) ([]atom, []int) {
	b, c := atomsOf(base), atomsOf(cur)
	w, i, n := matchWords(b, c, left), 0, 0
	cuts := make([]int, len(offsets))
	for k, offset := range offsets {
		for ; i < len(b) && n < offset; i++ {
			n += utf8.RuneCountInString(b[i].t)
		}
		cuts[k] = len(c)
		if h := slices.IndexFunc(w.hunks, func(h hunk) bool { return h.a0 == i && h.a1 > i }); h >= 0 {
			cuts[k] = w.hunks[h].b0
		} else if j := slices.IndexFunc(w.m[i:], func(j int) bool { return j >= 0 }); j >= 0 {
			cuts[k] = w.m[i+j]
		}
	}
	return c, cuts
}

func glues(a, b []Run) bool {
	x, y := atomsOf(a), atomsOf(b)
	return len(x) > 0 && len(y) > 0 && isWord(x[len(x)-1]) && isWord(y[0])
}

// mover carries one op out on the blocks of a page.
type mover struct {
	live.Reader
	o live.Op
	// rest and named are what a followed split or join tells the log.
	rest  []string
	named string
}

// Expand is the doc kind's hook for splits, joins, settled suggestions and edits of text that moved to another block.
func Expand(v live.Reader, o live.Op) (*live.Expansion, error) {
	if o.Coll != "blocks" {
		if o.Op == "split" || o.Op == "join" || o.Settles != "" {
			return nil, errRefused(o, errNotText)
		}
		return &live.Expansion{Ops: []live.Op{o}}, nil
	}
	left := min(*v.Budget, mergeSteps)
	*v.Budget -= left
	defer func(b *int) { *b += left }(v.Budget)
	v.Budget = &left
	x := &mover{Reader: v, o: o}
	ops, lost, err := x.follow()
	if err != nil || ops == nil {
		return nil, err
	}
	if len(ops) == 1 && (ops[0].Op == "split" || ops[0].Op == "join" || ops[0].Settles != "") {
		x.o = ops[0]
		e, err := x.carry()
		if e != nil {
			e.Unfollowed = lost
		}
		return e, err
	}
	return &live.Expansion{Ops: ops, Unfollowed: lost}, nil
}

func errRefused(o live.Op, err error) error {
	return &live.RefusedError{IDs: []string{o.Names()}, Reason: err.Error()}
}

type textBlock struct {
	runs []Run
	at   string
	poll bool
}

// text returns a live text block, or nil.
func (x mover) text(id string) (*textBlock, error) {
	d, err := x.Get(id)
	if err != nil || d == nil || !textTypes[str(d["type"])] {
		return nil, err
	}
	return &textBlock{joinRuns(typedRuns(d["runs"])), str(d["at"]), d["poll"] != nil}, nil
}

func (x mover) patch(id string, runs []Run) (live.Op, error) {
	raw, err := Marshal(append([]Run{}, runs...))
	return live.Op{Op: "patch", Coll: x.o.Coll, ID: id, Fields: map[string]json.RawMessage{"runs": raw}}, err
}

func (x mover) base() ([]Run, error) {
	if err := validRuns(x.o.Base["runs"], true); err != nil {
		return nil, errRefused(x.o, err)
	}
	return typedRuns(x.o.Base["runs"]), nil
}

// carry turns a split, a join or a settling patch into plain ops; nil when a block it needs or the suggestion is gone.
func (x mover) carry() (*live.Expansion, error) {
	o := x.o
	src, err := x.text(o.ID)
	if err == nil && src == nil && o.Op == "join" {
		if into, err := x.Into(o.ID); err != nil || into == "" {
			return nil, err
		}
		return &live.Expansion{Skip: true, Move: &live.Move{Op: o.Op, ID: o.ID, To: o.To, Named: x.named, Done: true}}, nil
	}
	if err != nil || src == nil {
		return nil, err
	}
	if o.Settles != "" {
		if !slices.ContainsFunc(src.runs, func(r Run) bool { return r.S == o.Settles }) {
			return nil, nil
		}
		return &live.Expansion{Ops: []live.Op{o}}, nil
	}
	there, err := x.Get(o.To)
	if err == nil && (src.poll || there["poll"] != nil) {
		return nil, errRefused(o, errPollText)
	}
	if err != nil || o.ID == o.To || there != nil && !textTypes[str(there["type"])] {
		return nil, err
	}
	if o.Op == "split" && there != nil {
		return &live.Expansion{}, nil
	}
	if o.Op == "join" {
		to, err := x.text(o.To)
		if err != nil || to == nil {
			return nil, err
		}
		var gap []Run
		if o.Apart == 1 && glues(to.runs, src.runs) {
			gap = []Run{{T: " "}}
		}
		p, err := x.patch(o.To, concat(to.runs, gap, src.runs))
		if err != nil {
			return nil, err
		}
		e := x.moved(src.runs, p, live.Op{Op: "delete", Coll: o.Coll, ID: o.ID})
		if len(src.runs) > 0 {
			if e.Move.Head, err = seam(concat(to.runs, gap), true); err == nil {
				e.Move.Tail, err = seam(concat(gap, src.runs), false)
			}
		}
		return e, err
	}
	base, err := x.base()
	if err != nil {
		return nil, err
	}
	atoms, at := cutAt(base, src.runs, o.Offset, x.Budget)
	tail := runsOf(atoms[at:])
	head, err := x.patch(o.ID, runsOf(atoms[:at]))
	if err != nil {
		return nil, err
	}
	next, err := x.fresh(src, tail)
	return x.moved(tail, head, next), err
}

// moved is a split or a join done with ops; one that carries no text is not a move to follow later.
func (x mover) moved(text []Run, ops ...live.Op) *live.Expansion {
	for i := range ops {
		ops[i].Moved = true
	}
	return &live.Expansion{Ops: ops, Move: &live.Move{Op: x.o.Op, ID: x.o.ID, To: x.o.To, Rest: x.rest, Named: x.named, Bare: len(text) == 0 && len(x.rest) == 0}}
}

// seam is the text next to where a join puts two texts together: the end of the first or the start of the second.
func seam(runs []Run, end bool) (json.RawMessage, error) {
	atoms := atomsOf(runs)
	if n := len(atoms) - seamAtoms; n > 0 && end {
		atoms = atoms[n:]
	} else if n > 0 {
		atoms = atoms[:seamAtoms]
	}
	kept := runsOf(atoms)
	for i, r := range kept {
		kept[i] = Run{T: r.T, S: r.S, K: r.K}
	}
	return Marshal(joinRuns(kept))
}

// fresh is the block a split makes, right after the one it was split from.
func (x mover) fresh(src *textBlock, runs []Run) (live.Op, error) {
	var d map[string]json.RawMessage
	if json.Unmarshal(x.o.Data, &d) != nil || !textTypes[str(d["type"])] {
		return live.Op{}, errRefused(x.o, errNotText)
	}
	ats, err := x.At()
	if err != nil {
		return live.Op{}, err
	}
	next := ""
	for id, at := range ats {
		if (at > src.at || at == src.at && id > x.o.ID) && (next == "" || at < next) {
			next = at
		}
	}
	at := str(d["at"])
	if at <= src.at || next != "" && at >= next {
		if k, err := sheet.KeyBetween(src.at, next); err == nil {
			at = k
		}
	}
	delete(d, "runs")
	delete(d, "poll")
	if d["at"], err = json.Marshal(at); err != nil {
		return live.Op{}, err
	}
	if len(runs) > 0 {
		if d["runs"], err = Marshal(runs); err != nil {
			return live.Op{}, err
		}
	}
	data, err := Marshal(d)
	return live.Op{Op: "set", Coll: x.o.Coll, ID: x.o.To, Data: data}, err
}

func (x mover) charge(runs []Run) {
	for _, r := range runs {
		*x.Follow -= len(r.T) + runCost
	}
}

// home returns id, or the text block that joins moved its text into, or "".
func (x mover) home(id string) (string, *textBlock, error) {
	for range maxFamily {
		d, err := x.Get(id)
		if err != nil {
			return "", nil, err
		}
		if d != nil {
			t, err := x.text(id)
			if t == nil {
				id = ""
			}
			return id, t, err
		}
		if id, err = x.Into(id); err != nil || id == "" {
			return "", nil, err
		}
	}
	return "", nil, nil
}

type member struct {
	id string
	textBlock
}

// trail is where the text that was in one block when the author saw it is now: the blocks, in the order of the text, and the other text
// that joins put before and after it there.
type trail struct {
	ids          []string
	before, tail []Run
}

// beside puts ours, made of base, back between the other text; words that were apart stay so.
func (t trail) beside(base, ours []Run) []Run {
	gap := func(a, b []Run, was bool) []Run {
		if glues(a, b) && !was {
			return []Run{{T: " "}}
		}
		return nil
	}
	if len(ours) == 0 {
		return concat(t.before, t.tail)
	}
	return concat(t.before, gap(t.before, ours, glues(t.before, base)), ours, gap(ours, t.tail, glues(base, t.tail)), t.tail)
}

// mine reports whether the author's tab made the move before the op.
func (x mover) mine(m live.Move) bool {
	return m.Client == x.Client
}

// place is the block the author split or joined to with m, called as it was when the author made the op.
func (x mover) place(m live.Move) (string, error) {
	at := m.ID
	if m.Op == "join" {
		at = m.To
	}
	if m.Named == "" {
		return at, nil
	}
	since, _, err := x.Moves(m.Made, "")
	at = m.Named
	for _, k := range since {
		if k.Seq <= *x.o.Seen && k.ID == at {
			at = k.To
		}
	}
	return at, err
}

// standing drops each move that the next one touching the same blocks took back, as an undo does, unless the author knew only one of them.
func (x mover) standing(moves []live.Move) (out []live.Move) {
	for _, m := range moves {
		k := len(out) - 1
		for k >= 0 && out[k].ID != m.ID && out[k].ID != m.To && out[k].To != m.ID && out[k].To != m.To {
			k--
		}
		if k >= 0 && !m.Done && !out[k].Done && x.mine(out[k]) == x.mine(m) && out[k].Op != m.Op && out[k].ID == m.To && out[k].To == m.ID {
			out = slices.Delete(out, k, k+1)
		} else {
			out = append(out, m)
		}
	}
	return out
}

// lead walks the moves the author had not seen; what the author's own tab had joined into the block, or split off with it, was part of its
// text already.
func (x mover) lead(id string, moves []live.Move) (t trail, err error) {
	mine := map[int]string{}
	for i, m := range moves {
		if x.mine(m) {
			if mine[i], err = x.place(m); err != nil {
				return t, err
			}
		}
	}
	t.ids = []string{id}
	at := func(id string) int { return slices.Index(t.ids, id) }
	for n, m := range slices.Backward(moves) {
		held, holds := m.To, m.Rest
		if m.Op == "join" {
			held, holds = mine[n], []string{m.ID}
		}
		if i := at(held); i >= 0 && mine[n] != "" {
			t.ids = slices.Insert(t.ids, i+1, slices.DeleteFunc(slices.Clone(holds), func(id string) bool { return at(id) >= 0 })...)
		}
	}
	held := slices.Clone(t.ids)
	for n, m := range moves {
		if m.Done {
			continue
		}
		from, to, known := at(m.ID), at(m.To), slices.Contains(held, mine[n])
		switch {
		case m.Op == "split":
			if from >= 0 && to < 0 && !known {
				t.ids = slices.Insert(t.ids, from+1, m.To)
			} else if known && from >= 0 {
				if from == len(t.ids)-1 {
					t.tail = nil
				}
				t.ids = append(t.ids[:from+1], slices.DeleteFunc(t.ids[from+1:], func(id string) bool { return !slices.Contains(held, id) })...)
			}
		case from >= 0 && to >= 0:
			t.ids = slices.Delete(t.ids, from, from+1)
		case from >= 0:
			if t.ids[from] = m.To; from == 0 {
				t.before = concat(typedRuns(m.Head), t.before)
			}
		case to == len(t.ids)-1 && to >= 0 && !known:
			t.tail = concat(t.tail, typedRuns(m.Tail))
		}
	}
	return t, nil
}

// family returns the text blocks that hold what was in id when the author last saw it, in the order of the text. lost: they are more
// than are followed, or the batch has read too much text to follow more.
func (x mover) family(id string) (all []member, t trail, lost bool, err error) {
	home, _, err := x.home(id)
	if err != nil {
		return nil, t, false, err
	}
	if home != "" {
		t.ids = []string{home}
	}
	if x.o.Seen != nil {
		moves, gone, err := x.Moves(*x.o.Seen, id)
		if err != nil || gone && (home == "" || home == id) {
			return nil, t, gone, err
		}
		led, err := x.lead(id, x.standing(moves))
		if err != nil {
			return nil, t, false, err
		}
		if slices.Contains(led.ids, home) || home == "" && len(led.ids) > 1 {
			t = led
		}
	}
	if len(t.ids) == 1 && t.ids[0] == id && t.before == nil && t.tail == nil {
		return nil, t, false, nil
	}
	if len(t.ids) > maxFamily || *x.Follow <= 0 {
		return nil, t, true, nil
	}
	for _, id := range t.ids {
		b, err := x.text(id)
		if err != nil {
			return nil, t, false, err
		}
		if b == nil {
			continue
		}
		if x.charge(b.runs); *x.Follow < 0 {
			return nil, t, true, nil
		}
		all = append(all, member{id, *b})
	}
	return all, t, false, nil
}

// follow points an op made before other people split or joined its text at the blocks that hold it now. nil: nothing is left to do it on;
// empty: it is done already.
func (x *mover) follow() (ops []live.Op, lost bool, err error) {
	o, same := x.o, []live.Op{x.o}
	switch {
	case o.Op == "set":
		ops, err := x.followSet()
		return ops, false, err
	case o.Op == "join":
		all, _, lost, err := x.family(o.To)
		if err != nil || len(all) == 0 {
			return same, lost, err
		}
		if i := slices.IndexFunc(all, func(b member) bool { return b.id == o.ID }); i > 0 {
			all = all[:i]
		}
		src, err := x.text(o.ID)
		if err != nil {
			return nil, false, err
		}
		if src != nil {
			above := slices.DeleteFunc(slices.Clone(all), func(b member) bool { return b.at > src.at || b.at == src.at && b.id >= o.ID })
			if len(above) > 0 {
				all = above
			}
		}
		if o.To = all[len(all)-1].id; o.To != x.o.To {
			x.named = x.o.To
		}
		return []live.Op{o}, false, nil
	case o.Base["runs"] == nil:
		return same, false, nil
	}
	all, t, lost, err := x.family(o.ID)
	if err != nil || len(all) == 0 {
		return same, lost, err
	}
	base, err := x.base()
	if err != nil {
		return nil, false, err
	}
	base = concat(t.before, base, t.tail)
	var parts [][]Run
	ends, end := make([]int, len(all)), 0
	for i, b := range all {
		parts = append(parts, b.runs)
		end += textLength(b.runs)
		ends[i] = end
	}
	whole := concat(parts...)
	if o.Op == "split" {
		atoms, at := cutAt(base, whole, min(textLength(t.before)+o.Offset, textLength(base)-textLength(t.tail)), x.Budget)
		n := length(atoms[:at])
		i := slices.IndexFunc(ends, func(e int) bool { return n <= e })
		if i > 0 {
			n -= ends[i-1]
		}
		for _, b := range all[i+1:] {
			x.rest = append(x.rest, b.id)
		}
		raw, err := Marshal(append([]Run{}, all[i].runs...))
		if all[i].id != o.ID {
			x.named = o.ID
		}
		o.ID, o.Offset, o.Base = all[i].id, n, map[string]json.RawMessage{"runs": raw}
		return []live.Op{o}, false, err
	}
	was, err := x.Get(o.ID)
	if err != nil {
		return nil, false, err
	}
	ops, err = x.spread(all, t, base, whole, ends, was == nil)
	return ops, false, err
}

// spread merges a patch or a delete into the text of several blocks and cuts the result where they are cut now.
func (x mover) spread(all []member, t trail, base, whole []Run, ends []int, moved bool) ([]live.Op, error) {
	o := x.o
	if o.Settles != "" && !slices.ContainsFunc(whole, func(r Run) bool { return r.S == o.Settles }) {
		return nil, nil
	}
	var ours []Run
	if raw := o.Fields["runs"]; raw != nil {
		if err := validRuns(raw, true); err != nil {
			return nil, errRefused(o, err)
		}
		ours = typedRuns(raw)
	}
	ours = t.beside(typedRuns(o.Base["runs"]), ours)
	out, from := []live.Op{}, 0
	atoms, cuts := cutsAt(whole, mergeRuns(base, ours, whole, x.Budget), ends[:len(ends)-1], x.Budget)
	for i, b := range all {
		to := len(atoms)
		if i < len(cuts) {
			to = cuts[i]
		}
		var part []Run
		if from < to {
			part = runsOf(atoms[from:to])
		}
		from = max(from, to)
		if o.Op == "delete" && len(part) == 0 && !moved {
			out = append(out, live.Op{Op: "delete", Coll: o.Coll, ID: b.id})
			continue
		}
		if sameRuns(part, b.runs) {
			continue
		}
		p, err := x.patch(b.id, part)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	rest := maps.Clone(o.Fields)
	if delete(rest, "runs"); !moved && len(rest) > 0 {
		out = append(out, live.Op{Op: "patch", Coll: o.Coll, ID: o.ID, Fields: rest})
	}
	return out, nil
}

// followSet drops the undo of a delete whose text a join has kept elsewhere.
func (x mover) followSet() ([]live.Op, error) {
	same := []live.Op{x.o}
	if x.o.Base["runs"] == nil {
		return same, nil
	}
	if d, err := x.Get(x.o.ID); err != nil || d != nil {
		return same, err
	}
	_, t, err := x.home(x.o.ID)
	if err != nil || t == nil {
		return same, err
	}
	if x.charge(t.runs); *x.Follow < 0 {
		return same, nil
	}
	var d map[string]json.RawMessage
	if json.Unmarshal(x.o.Data, &d) != nil {
		return same, nil
	}
	if raw := d["runs"]; raw != nil {
		if err := validRuns(raw, true); err != nil {
			return nil, errRefused(x.o, err)
		}
	}
	if sameRuns(restoreRuns(typedRuns(d["runs"]), t.runs, x.Budget), t.runs) {
		return []live.Op{}, nil
	}
	return same, nil
}
