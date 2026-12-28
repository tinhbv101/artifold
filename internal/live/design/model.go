// Package design is the live kind for HTML artboards on a canvas, with pinned comments.
package design

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"

	"teampages/internal/live"
)

// Kind is the design live kind.
var Kind = live.Kind{Name: "design", Marker: "_rt/design@1.js", SeedFile: "design.json", Label: "Thiết kế",
	Colls:    []string{"meta", "artboards", "html", "components", "comments"},
	Validate: Validate, Check: Check, Stamp: Stamp, ParseSeed: ParseSeed, Reclaim: reclaimOps,
	Limits: live.Limits{MaxRecords: MaxRecords, MaxBytes: 8 << 20, MaxRecordBytes: 1 << 20}, Private: []string{"comments"}, SoftDelete: []string{"artboards"}, Text: Text, Copy: copyRules,
	Reveals: reveals, Shown: shownRecords}

// Gap is the horizontal space between artboards placed side by side.
const Gap = 80

// Artboard is a non-gone artboard's layout record.
type Artboard struct {
	ID    string  `json:"id"`
	Name  string  `json:"name"`
	Kind  string  `json:"kind"`
	X     float64 `json:"x"`
	Y     float64 `json:"y"`
	W     float64 `json:"w"`
	H     float64 `json:"h"`
	Start bool    `json:"start,omitempty"`
	gone  bool
}

// Comment is one comment; a thread's first comment carries the pin and Replies.
type Comment struct {
	ID       string    `json:"id"`
	Board    string    `json:"board"`
	X        float64   `json:"x"`
	Y        float64   `json:"y"`
	Text     string    `json:"text"`
	By       string    `json:"by"`
	UID      int64     `json:"uid"`
	At       int64     `json:"at"`
	Resolved bool      `json:"resolved,omitempty"`
	Replies  []Comment `json:"replies,omitempty"`
	parent   string
	gone     bool
}

// Component is a master: an HTML fragment and CSS that instances in artboards render from.
type Component struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	HTML string `json:"html"`
	CSS  string `json:"css"`
}

type htmlBody struct {
	text string
	seq  int64
}

// Design is a read-only view of a design page's records.
type Design struct {
	title     string
	order     []string
	artboards map[string]Artboard // gone ones included, for Check-like lookups
	html      map[string]htmlBody
	comments  []Comment
	comps     []Component
}

// Load builds a view from a snapshot; deleted records are ignored.
func Load(recs []live.Record) *Design {
	d := &Design{artboards: map[string]Artboard{}, html: map[string]htmlBody{}}
	for _, r := range recs {
		if r.Deleted {
			continue
		}
		var m map[string]json.RawMessage
		_ = json.Unmarshal(r.Data, &m) // records passed Validate; a bad one reads as empty
		switch r.Coll {
		case "meta":
			if r.ID == "design" {
				d.title = str(m["title"])
				_ = json.Unmarshal(m["order"], &d.order)
			}
		case "artboards":
			a := Artboard{ID: r.ID, Name: str(m["name"]), Kind: str(m["kind"]), Start: isOne(m["start"]), gone: isOne(m["gone"])}
			a.X, _ = num(m["x"])
			a.Y, _ = num(m["y"])
			a.W, _ = num(m["w"])
			a.H, _ = num(m["h"])
			d.artboards[r.ID] = a
		case "html":
			d.html[r.ID] = htmlBody{str(m["html"]), r.Seq}
		case "components":
			d.comps = append(d.comps, Component{ID: r.ID, Name: str(m["name"]), HTML: str(m["html"]), CSS: str(m["css"])})
		case "comments":
			c := Comment{ID: r.ID, Board: str(m["board"]), Text: str(m["text"]), By: str(m["by"]),
				Resolved: isOne(m["resolved"]), parent: str(m["parent"]), gone: isOne(m["gone"])}
			c.X, _ = num(m["x"])
			c.Y, _ = num(m["y"])
			_ = json.Unmarshal(m["uid"], &c.UID)
			_ = json.Unmarshal(m["at"], &c.At)
			d.comments = append(d.comments, c)
		}
	}
	return d
}

// Order is meta.order as stored, gone artboards included.
func (d *Design) Order() []string { return slices.Clone(d.order) }

// Title is meta.title.
func (d *Design) Title() string { return d.title }

// Artboards returns non-gone artboards in meta.order, unlisted ones after it by x then id.
func (d *Design) Artboards() []Artboard {
	var out, rest []Artboard
	listed := map[string]bool{}
	for _, id := range d.order {
		if a, ok := d.artboards[id]; ok && !a.gone && !listed[id] {
			out = append(out, a)
			listed[id] = true
		}
	}
	for _, a := range d.artboards {
		if !a.gone && !listed[a.ID] {
			rest = append(rest, a)
		}
	}
	slices.SortFunc(rest, func(a, b Artboard) int { return cmp.Or(cmp.Compare(a.X, b.X), strings.Compare(a.ID, b.ID)) })
	return append(out, rest...)
}

// ByID finds a non-gone artboard.
func (d *Design) ByID(id string) (Artboard, bool) {
	a, ok := d.artboards[id]
	return a, ok && !a.gone
}

// ByName lists non-gone artboards with exactly this name, in canvas order.
func (d *Design) ByName(name string) []Artboard {
	return slices.DeleteFunc(d.Artboards(), func(a Artboard) bool { return a.Name != name })
}

// HTML returns an artboard's HTML and its record's seq; seq 0 when there is no html record.
func (d *Design) HTML(id string) (string, int64) {
	h := d.html[id]
	return h.text, h.seq
}

// Components returns the masters by id.
func (d *Design) Components() []Component {
	return slices.SortedFunc(slices.Values(d.comps), func(a, b Component) int { return strings.Compare(a.ID, b.ID) })
}

// Threads returns non-gone threads with their non-gone replies, open first, then by time; open limits to unresolved.
func (d *Design) Threads(open bool) []Comment {
	replies := map[string][]Comment{}
	var out []Comment
	for _, c := range d.comments {
		switch {
		case c.gone:
		case c.parent != "":
			replies[c.parent] = append(replies[c.parent], c)
		case !open || !c.Resolved:
			out = append(out, c)
		}
	}
	byTime := func(a, b Comment) int { return cmp.Or(cmp.Compare(a.At, b.At), strings.Compare(a.ID, b.ID)) }
	for i := range out {
		out[i].Replies = slices.SortedFunc(slices.Values(replies[out[i].ID]), byTime)
	}
	slices.SortFunc(out, func(a, b Comment) int {
		if a.Resolved != b.Resolved {
			if a.Resolved {
				return 1
			}
			return -1
		}
		return byTime(a, b)
	})
	return out
}

// Check enforces references on the merged batch: html and comments name an artboard (gone allowed), a reply
// names a thread on the same board, meta.order lists artboards, and hard deletes leave nothing pointing at them.
func Check(read func(coll string) ([]live.Record, error), ops []live.Op) error {
	var recs []live.Record
	for _, coll := range slices.Sorted(maps.Keys(checkReads(ops))) {
		rs, err := read(coll)
		if err != nil {
			return err
		}
		recs = append(recs, rs...)
	}
	d := Load(recs)
	comments := map[string]Comment{}
	for _, c := range d.comments {
		comments[c.ID] = c
	}
	for _, o := range ops {
		if err := checkOp(d, comments, o); err != nil {
			return &live.RefusedError{IDs: []string{o.ID}, Reason: err.Error()}
		}
	}
	return nil
}

// checkReads names the collections the batch's rules need; artboard moves need none, and only
// artboard deletes read the large html collection.
func checkReads(ops []live.Op) map[string]bool {
	need := map[string]bool{}
	for _, o := range ops {
		var colls []string
		switch {
		case o.Op == "delete" && o.Coll == "artboards":
			colls = []string{"html", "comments", "meta"}
		case o.Op == "delete" && o.Coll == "comments":
			colls = []string{"comments"}
		case o.Op == "delete" && o.Coll == "html":
			colls = []string{"artboards"}
		case o.Op == "delete":
		case o.Coll == "html" && o.Op == "set":
			colls = []string{"artboards"}
		case o.Coll == "comments":
			colls = []string{"artboards", "comments"}
		case o.Coll == "meta":
			colls = []string{"artboards", "meta"}
		}
		for _, c := range colls {
			need[c] = true
		}
	}
	return need
}

func checkOp(d *Design, comments map[string]Comment, o live.Op) error {
	_, artboard := d.artboards[o.ID]
	if o.Op == "delete" {
		switch o.Coll {
		case "artboards":
			_, h := d.html[o.ID]
			if h || slices.Contains(d.order, o.ID) || slices.ContainsFunc(d.comments, func(c Comment) bool { return c.Board == o.ID }) {
				return errors.New("xoá artboard phải xoá cả HTML, bình luận và vị trí của nó")
			}
		case "comments":
			if slices.ContainsFunc(d.comments, func(c Comment) bool { return c.parent == o.ID }) {
				return errors.New("xoá bình luận phải xoá cả các trả lời")
			}
		case "html":
			if a, ok := d.artboards[o.ID]; ok && !a.gone {
				return errors.New("không xoá được HTML của artboard đang dùng")
			}
		}
		return nil
	}
	switch o.Coll {
	case "html":
		// A patch reaches only a live html record, whose artboard a hard delete must take with it.
		if o.Op == "set" && !artboard {
			return errors.New("HTML phải thuộc một artboard có sẵn")
		}
	case "comments":
		c, found := comments[o.ID]
		if !found { // the store skipped a patch on a dropped comment
			return nil
		}
		if _, ok := d.artboards[c.Board]; !ok {
			return errors.New("bình luận phải gắn với một artboard có sẵn")
		}
		if c.parent != "" {
			p, ok := comments[c.parent]
			if !ok || p.parent != "" || p.Board != c.Board {
				return errors.New("trả lời phải thuộc một chuỗi bình luận trên cùng artboard")
			}
		}
	case "meta":
		for _, id := range d.order {
			if _, ok := d.artboards[id]; !ok {
				return fmt.Errorf("meta.order có artboard không tồn tại: %s", id)
			}
		}
	}
	return nil
}

type seedArtboard struct {
	Name  string   `json:"name"`
	Kind  string   `json:"kind"`
	W     *float64 `json:"w"`
	H     *float64 `json:"h"`
	X     *float64 `json:"x"`
	Y     *float64 `json:"y"`
	HTML  string   `json:"html"`
	Start int      `json:"start"`
}

// ParseSeed reads design.json {artboards:[…]}; a missing, broken or empty file seeds one blank web artboard.
func ParseSeed(b []byte) ([]live.Op, error) {
	var file struct {
		Artboards []seedArtboard `json:"artboards"`
	}
	if b != nil {
		if err := json.Unmarshal(b, &file); err != nil {
			log.Printf("design.json: %v; seeding the default design", err)
			file.Artboards = nil // a failed decode may have filled part of it
		}
	}
	if len(file.Artboards) == 0 {
		file.Artboards = []seedArtboard{{}}
	}
	var ops []live.Op
	order := []string{}
	next := 0.0
	for i, s := range file.Artboards {
		id := fmt.Sprint("a", i+1)
		kind := cmp.Or(s.Kind, "web")
		size := Sizes[kind]
		a := map[string]any{"name": cmp.Or(s.Name, fmt.Sprint("Màn hình ", i+1)), "kind": kind,
			"x": or(s.X, next), "y": or(s.Y, 0), "w": or(s.W, size[0]), "h": or(s.H, size[1])}
		if s.Start == 1 {
			a["start"] = 1
		}
		next = max(next, a["x"].(float64)+a["w"].(float64)+Gap)
		ops = append(ops, setOp("artboards", id, a), setOp("html", id, map[string]any{"html": s.HTML}))
		order = append(order, id)
	}
	return append(ops, setOp("meta", "design", map[string]any{"v": 1, "title": "", "order": order})), nil
}

func or(p *float64, def float64) float64 {
	if p == nil {
		return def
	}
	return *p
}

func setOp(coll, id string, v any) live.Op {
	b, _ := Marshal(v) // maps of plain values always encode
	return live.Op{Op: "set", Coll: coll, ID: id, Data: b}
}
