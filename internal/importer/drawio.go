package importer

import (
	"bytes"
	"cmp"
	"compress/flate"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/live"
)

var (
	colorRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	brRe    = regexp.MustCompile(`(?i)<br\s*/?>|</div>|</p>|</li>`)
	tagRe   = regexp.MustCompile(`<[^>]*>`)
)

type mxCell struct {
	id, value, style, parent, source, target string
	vertex, edge                             bool
	x, y, w, h                               float64
}

type mxDiagram struct {
	name  string
	cells []*mxCell
	text  strings.Builder
	full  bool
}

const (
	maxDiagrams = 50
	maxCells    = 5000
)

type mxScan struct {
	a        *archive
	lim      Limits
	diagrams []*mxDiagram
	cur      *mxDiagram
	cell     *mxCell
	objID    string
	objLabel string
	inDiag   bool
}

func convertDrawio(a *archive, name string, lim Limits) ([]output, error) {
	b, err := a.read(name, lim.TextFile)
	if err != nil {
		return nil, err
	}
	s := &mxScan{a: a, lim: lim}
	if err := scanXML(bytes.NewReader(b), false, lim, s.token); err != nil {
		return nil, err
	}
	for _, d := range s.diagrams {
		if len(d.cells) == 0 && strings.TrimSpace(d.text.String()) != "" {
			if err := s.inflate(d); err != nil {
				return nil, err
			}
		}
	}
	if len(s.diagrams) == 0 {
		return nil, ErrFormat
	}
	base := titleOf(name)
	var outs []output
	for i, d := range s.diagrams {
		title := base
		if len(s.diagrams) > 1 {
			title = truncate(base+" - "+firstNonEmpty(d.name, strconv.Itoa(i+1)), 200)
		}
		o, err := boardFromCells(title, d.cells)
		if err != nil {
			return nil, err
		}
		if d.full {
			o.skipped = append(o.skipped, Skipped{title, fmt.Sprintf("sơ đồ có hơn %d ô, phần sau bị bỏ", maxCells)})
		}
		outs = append(outs, o)
	}
	return outs, nil
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func (s *mxScan) diagram() *mxDiagram {
	if s.cur == nil {
		s.cur = &mxDiagram{}
		s.diagrams = append(s.diagrams, s.cur)
	}
	return s.cur
}

func (s *mxScan) token(tok xml.Token) error {
	switch t := tok.(type) {
	case xml.StartElement:
		switch t.Name.Local {
		case "diagram":
			if len(s.diagrams) >= maxDiagrams {
				return fmt.Errorf("%w: tối đa %d trang sơ đồ mỗi tệp", errXMLLimit, maxDiagrams)
			}
			s.cur = &mxDiagram{name: attr(t, "name")}
			s.diagrams = append(s.diagrams, s.cur)
			s.inDiag = true
		case "UserObject", "object":
			s.objID, s.objLabel = attr(t, "id"), attr(t, "label")
		case "mxCell":
			c := &mxCell{id: attr(t, "id"), value: attr(t, "value"), style: attr(t, "style"), parent: attr(t, "parent"),
				source: attr(t, "source"), target: attr(t, "target"), vertex: attr(t, "vertex") == "1", edge: attr(t, "edge") == "1"}
			if c.id == "" {
				c.id = s.objID
			}
			if !hasAttr(t, "value") && s.objLabel != "" {
				c.value = s.objLabel
			}
			d := s.diagram()
			if len(d.cells) >= maxCells {
				d.full, s.cell = true, nil
				return nil
			}
			d.cells = append(d.cells, c)
			s.cell = c
		case "mxGeometry":
			if s.cell != nil && attr(t, "as") == "geometry" {
				s.cell.x, s.cell.y = num(attr(t, "x")), num(attr(t, "y"))
				s.cell.w, s.cell.h = num(attr(t, "width")), num(attr(t, "height"))
			}
		}
	case xml.EndElement:
		switch t.Name.Local {
		case "diagram":
			s.cur, s.inDiag = nil, false
		case "mxCell":
			s.cell = nil
		case "UserObject", "object":
			s.objID, s.objLabel = "", ""
		}
	case xml.CharData:
		if s.inDiag && s.cur != nil && len(s.cur.cells) == 0 {
			if int64(s.cur.text.Len()+len(t)) > s.lim.TextFile {
				return ErrBomb
			}
			s.cur.text.Write(t)
		}
	}
	return nil
}

func (s *mxScan) inflate(d *mxDiagram) error {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(d.text.String()))
	if err != nil {
		return fmt.Errorf("%w: sơ đồ nén không đọc được", errBadXML)
	}
	out, err := s.a.inflate(flate.NewReader(bytes.NewReader(raw)), s.lim.TextFile)
	switch {
	case errors.Is(err, ErrBomb), errors.Is(err, errFileTooLarge):
		return ErrBomb
	case err != nil:
		return fmt.Errorf("%w: sơ đồ nén không đọc được", errBadXML)
	}
	text := string(out)
	if u, err := url.PathUnescape(text); err == nil {
		text = u
	}
	inner := &mxScan{a: s.a, lim: s.lim, cur: d}
	return scanXML(strings.NewReader(text), false, s.lim, inner.token)
}

func num(s string) float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return max(-1e6, min(1e6, v))
}

func parseStyle(st string) (string, map[string]string) {
	kv := map[string]string{}
	shape := ""
	for _, part := range strings.Split(st, ";") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case !ok && k != "" && shape == "":
			shape = k
		case ok:
			kv[k] = v
		}
	}
	if s := kv["shape"]; s != "" {
		shape = s
	}
	return shape, kv
}

func label(c *mxCell, kv map[string]string) string {
	v := c.value
	if kv["html"] == "1" {
		v = tagRe.ReplaceAllString(brRe.ReplaceAllString(v, "\n"), "")
		v = html.UnescapeString(v)
	}
	return truncate(strings.TrimSpace(v), 2000)
}

var shapeKinds = map[string]string{
	"ellipse": "ellipse", "doubleEllipse": "ellipse", "rhombus": "diamond", "cylinder": "cylinder", "cylinder3": "cylinder",
	"datastore": "cylinder", "triangle": "triangle", "hexagon": "hexagon", "parallelogram": "parallelogram", "cloud": "cloud",
}

type boardBuild struct {
	cells   map[string]*mxCell
	ids     map[string]string
	els     map[string]map[string]any
	back    []string
	front   []string
	arrows  []string
	skipped []Skipped
	n       int
}

func (b *boardBuild) newID(src string) string {
	b.n++
	id := "e" + strconv.Itoa(b.n)
	b.ids[src] = id
	return id
}

func (b *boardBuild) abs(c *mxCell) (float64, float64) {
	x, y := c.x, c.y
	for i, p := 0, b.cells[c.parent]; p != nil && p.vertex && i < 100; i, p = i+1, b.cells[p.parent] {
		x, y = x+p.x, y+p.y
	}
	return x, y
}

func isSwimlane(c *mxCell) bool {
	shape, _ := parseStyle(c.style)
	return c.vertex && shape == "swimlane"
}

func boardFromCells(title string, cells []*mxCell) (output, error) {
	b := &boardBuild{cells: map[string]*mxCell{}, ids: map[string]string{}, els: map[string]map[string]any{}}
	for _, c := range cells {
		if c.id != "" {
			b.cells[c.id] = c
		}
	}
	labels := map[string][]string{}
	for _, c := range cells {
		p := b.cells[c.parent]
		switch {
		case !c.vertex:
		case p != nil && p.edge:
			_, kv := parseStyle(c.style)
			if l := label(c, kv); l != "" {
				labels[p.id] = append(labels[p.id], l)
			}
		case p != nil && isSwimlane(p) && isSwimlane(c):
		default:
			b.vertex(c)
		}
	}
	for _, c := range cells {
		if c.edge {
			b.edge(c, labels[c.id])
		}
	}
	order := append(append(b.back, b.front...), b.arrows...)
	limit := live.MaxRecords - 1
	if len(order) > limit {
		for _, id := range order[limit:] {
			delete(b.els, id)
		}
		order = order[:limit]
		b.skipped = append(b.skipped, Skipped{title, fmt.Sprintf("bảng trắng có hơn %d phần tử, phần sau bị bỏ", limit)})
	}
	seed, err := json.Marshal(map[string]any{"meta": map[string]any{"v": 1, "title": title, "order": order}, "elements": b.els})
	return output{title: title, kind: live.Board.Name, seed: seed, skipped: b.skipped}, err
}

func (b *boardBuild) vertex(c *mxCell) {
	shape, kv := parseStyle(c.style)
	text := label(c, kv)
	x, y := b.abs(c)
	el := map[string]any{"x": x, "y": y}
	switch {
	case shape == "group":
		return
	case shape == "image":
		b.skipped = append(b.skipped, Skipped{firstNonEmpty(text, "ảnh "+c.id), "ảnh trong draw.io không được nhập"})
		return
	case shape == "text" || kv["text"] == "1":
		if text == "" {
			return
		}
		el["type"], el["text"], el["wrap"] = "text", text, max(c.w, 40)
	case shape == "swimlane":
		b.lanes(c, el, text, kv)
		id := b.newID(c.id)
		b.els[id] = el
		b.back = append(b.back, id)
		return
	default:
		kind, ok := shapeKinds[shape]
		switch {
		case ok:
		case shape == "" && kv["rounded"] == "1":
			kind = "rounded"
		case shape == "" || shape == "rect" || shape == "rectangle":
			kind = "rect"
		default:
			kind = "rounded"
		}
		el["type"], el["kind"], el["w"], el["h"] = "shape", kind, max(c.w, 10), max(c.h, 10)
		if text != "" {
			el["text"] = text
		}
	}
	if colorRe.MatchString(kv["fillColor"]) {
		el["color"] = strings.ToLower(kv["fillColor"])
	}
	if colorRe.MatchString(kv["strokeColor"]) {
		el["stroke"] = strings.ToLower(kv["strokeColor"])
	}
	id := b.newID(c.id)
	b.els[id] = el
	b.front = append(b.front, id)
}

func (b *boardBuild) lanes(c *mxCell, el map[string]any, text string, kv map[string]string) {
	orientation := "vertical"
	if kv["horizontal"] == "0" {
		orientation = "horizontal"
	}
	type lane struct {
		at  float64
		val map[string]any
	}
	var found []lane
	for _, ch := range b.cells {
		if ch.parent == c.id && isSwimlane(ch) {
			found = append(found, lane{laneAt(ch, orientation), map[string]any{"title": label(ch, map[string]string{"html": "1"}), "size": laneSize(ch, orientation)}})
		}
	}
	slices.SortFunc(found, func(a, b lane) int { return cmp.Compare(a.at, b.at) })
	var lanes []map[string]any
	for _, l := range found {
		lanes = append(lanes, l.val)
	}
	if len(lanes) == 0 {
		lanes = []map[string]any{{"title": text, "size": laneSize(c, orientation)}}
	}
	if len(lanes) > 20 {
		lanes = lanes[:20]
	}
	el["type"], el["w"], el["h"], el["title"], el["orientation"], el["lanes"] = "lanes", max(c.w, 40), max(c.h, 40), text, orientation, lanes
}

func laneSize(c *mxCell, orientation string) float64 {
	if orientation == "horizontal" {
		return c.h
	}
	return c.w
}

func laneAt(c *mxCell, orientation string) float64 {
	if orientation == "horizontal" {
		return c.y
	}
	return c.x
}

func (b *boardBuild) edge(c *mxCell, extra []string) {
	from, okF := b.ids[c.source]
	to, okT := b.ids[c.target]
	_, kv := parseStyle(c.style)
	text := strings.Join(append([]string{label(c, kv)}, extra...), " ")
	if !okF || !okT {
		b.skipped = append(b.skipped, Skipped{firstNonEmpty(text, "mũi tên "+c.id), "mũi tên thiếu điểm đầu hoặc điểm cuối"})
		return
	}
	el := map[string]any{"type": "arrow", "from": from, "to": to}
	if t := strings.TrimSpace(text); t != "" {
		el["label"] = truncate(t, 2000)
	}
	if strings.Contains(kv["edgeStyle"], "orthogonal") || strings.Contains(kv["edgeStyle"], "elbow") {
		el["route"] = "orthogonal"
	} else if kv["curved"] == "1" {
		el["route"] = "curved"
	}
	if kv["dashed"] == "1" {
		el["lineStyle"] = "dashed"
	}
	if kv["endArrow"] == "none" {
		el["headEnd"] = "none"
	}
	if s := kv["startArrow"]; s != "" && s != "none" {
		el["headStart"] = "arrow"
	}
	id := b.newID(c.id)
	b.els[id] = el
	b.arrows = append(b.arrows, id)
}
