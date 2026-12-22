package templates

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/tasks"
)

// Preview is a thumbnail drawn as boxes in seed coordinates.
type Preview struct {
	ViewBox string
	Boxes   []Box
}

type Box struct {
	X, Y, W, H float64
	Fill       string
}

var palette = map[string]string{"yellow": "#fde68a", "peach": "#fed7aa", "pink": "#fbcfe8", "green": "#bbf7d0",
	"blue": "#bfdbfe", "purple": "#ddd6fe", "white": "#ffffff"}

var hexColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func fill(c, def string) string {
	if p, ok := palette[c]; ok {
		return p
	}
	if hexColor.MatchString(c) {
		return c
	}
	return def
}

func preview(kind string, seed []byte) Preview {
	var boxes []Box
	switch kind {
	case live.Board.Name:
		boxes = boardBoxes(seed)
	case design.Kind.Name:
		boxes = designBoxes(seed)
	case doc.Kind.Name:
		boxes = docBoxes(seed)
	case tasks.Kind.Name:
		boxes = taskBoxes(seed)
	case form.Kind.Name:
		boxes = formBoxes(seed)
	case dashboard.Kind.Name:
		boxes = dashboardBoxes(seed)
	default:
		boxes = sheetBoxes()
	}
	return framed(boxes)
}

type element struct {
	Type, Kind, Color string
	X, Y, W, H        float64
	Stereotype        string
	Sections          [][]json.RawMessage
}

func boardBoxes(seed []byte) []Box {
	var file struct {
		Meta     struct{ Order []string }
		Elements map[string]element
	}
	if err := json.Unmarshal(seed, &file); err != nil {
		panic(err)
	}
	var out []Box
	for _, id := range file.Meta.Order {
		e, ok := file.Elements[id]
		if !ok || e.Type == "arrow" || e.Type == "text" {
			continue
		}
		def := "#e7e5e4"
		if e.Type == "container" {
			def = "#f5f5f4"
		}
		if e.Type == "record" && e.H == 0 {
			e.H = recordHeight(e)
		}
		out = append(out, Box{e.X, e.Y, max(e.W, 40), max(e.H, 30), fill(e.Color, def)})
	}
	return out
}

func recordHeight(e element) float64 {
	h := 34.0
	if e.Stereotype != "" {
		h += 16
	}
	for _, s := range e.Sections {
		h += 8 + 26*float64(len(s))
	}
	return h
}

func designBoxes(seed []byte) []Box {
	ops, err := design.ParseSeed(seed)
	if err != nil {
		panic(err)
	}
	var out []Box
	for _, o := range ops {
		if o.Coll != "artboards" {
			continue
		}
		var a struct{ X, Y, W, H float64 }
		if err := json.Unmarshal(o.Data, &a); err != nil {
			panic(err)
		}
		out = append(out, Box{a.X, a.Y, a.W, a.H, "#ffffff"})
	}
	return out
}

func docBoxes(seed []byte) []Box {
	ops, err := doc.ParseSeed(seed)
	if err != nil {
		panic(err)
	}
	out := []Box{{0, 0, 400, 520, "#ffffff"}}
	y := 30.0
	for _, o := range ops {
		var b doc.Block
		if err := json.Unmarshal(o.Data, &b); err != nil {
			panic(err)
		}
		w, h, f := 300.0, 10.0, "#d6d3d1"
		if b.Type == "heading" {
			w, h, f = 220, 22-4*float64(b.Level), "#78716c"
		}
		out = append(out, Box{40, y, w, h, f})
		y += h + 14
	}
	return out
}

func taskBoxes(seed []byte) []Box {
	ops, err := tasks.ParseSeed(seed)
	if err != nil {
		panic(err)
	}
	var recs []live.Record
	for _, o := range ops {
		recs = append(recs, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data})
	}
	b := tasks.Load(recs)
	var out []Box
	for i, col := range b.Columns() {
		x := float64(i) * 130
		out = append(out, Box{x, 0, 120, 320, fill(col.Color, "#f5f5f4")})
		for j := range b.Cards(col.ID) {
			out = append(out, Box{x + 8, 30 + float64(j)*54, 104, 46, "#ffffff"})
		}
	}
	return out
}

func formBoxes(seed []byte) []Box {
	ops, err := form.ParseSeed(seed)
	if err != nil {
		panic(err)
	}
	var recs []live.Record
	for _, o := range ops {
		recs = append(recs, live.Record{Coll: o.Coll, ID: o.ID, Data: o.Data})
	}
	out := []Box{{0, 0, 320, 40, "#bfdbfe"}}
	y := 52.0
	for _, f := range form.Load(recs).Fields {
		if f.Type == "heading" {
			out = append(out, Box{0, y, 200, 18, "#d6d3d1"})
			y += 28
			continue
		}
		out = append(out, Box{0, y, 160, 10, "#d6d3d1"}, Box{0, y + 14, 320, 24, "#ffffff"})
		y += 48
	}
	return out
}

func dashboardBoxes(seed []byte) []Box {
	ops, err := dashboard.ParseSeed(seed)
	if err != nil {
		panic(err)
	}
	fills := map[string]string{"text": "#f5f5f4", "kpi": "#bfdbfe", "chart": "#bbf7d0", "table": "#ffffff"}
	var out []Box
	for _, o := range ops {
		var c dashboard.Card
		if json.Unmarshal(o.Data, &c) == nil {
			out = append(out, Box{float64(c.X * 30), float64(c.Y * 30), float64(c.W*30 - 6), float64(c.H*30 - 6), fills[c.Type]})
		}
	}
	return out
}

func sheetBoxes() []Box {
	var out []Box
	for r := range 7 {
		for c := range 4 {
			f := "#ffffff"
			if r == 0 {
				f = "#d6d3d1"
			}
			out = append(out, Box{float64(c * 100), float64(r * 30), 100, 30, f})
		}
	}
	return out
}

func framed(boxes []Box) Preview {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for _, b := range boxes {
		x0, y0 = min(x0, b.X), min(y0, b.Y)
		x1, y1 = max(x1, b.X+b.W), max(y1, b.Y+b.H)
	}
	pad := max(x1-x0, y1-y0) * 0.04
	return Preview{fmt.Sprintf("%.0f %.0f %.0f %.0f", x0-pad, y0-pad, x1-x0+2*pad, y1-y0+2*pad), boxes}
}
