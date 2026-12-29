package dashboard

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
)

var errLost = errors.New("vùng dữ liệu đã chọn không còn trong bảng tính")

var errTooMany = &live.RefusedError{Reason: "mỗi lần chỉ đổi được nguồn của thẻ trên tối đa 20 bảng tính; hãy chia ra nhiều lần"}

func (s Source) letters() []string {
	out := slices.Clone(s.Series)
	for _, l := range []string{s.Col, s.Label} {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

// Pin holds the cells of a sheet source. Page and Range repeat the source it was made for, so that a change of either shows.
type Pin struct {
	sheet.Pin
	Page  string `json:"page"`
	Range string `json:"range"`
}

// complete keeps the columns of the pin that s names; ok is false when s names cells the pin does not hold.
func (s Source) complete() (Source, bool) {
	if s.At == nil || s.At.Page != s.Page || s.At.Range != s.Range {
		return s, false
	}
	at := *s.At
	at.Cols = nil
	for _, l := range s.letters() {
		id := s.At.Cols[strings.ToUpper(l)]
		if id == "" {
			return s, false
		}
		if at.Cols == nil {
			at.Cols = map[string]string{}
		}
		at.Cols[strings.ToUpper(l)] = id
	}
	s.At = &at
	return s, true
}

// pinned is a sheet source that names its cells as they stand in g now, but for those its pin holds already. It has no pin when the
// cells of a new range are not there. With restore the addresses are old ones, so a column its pin does not hold is left out, which
// stops the card, as is one that is not there in a range that was pinned before.
func (s Source) pinned(g *sheet.Grid, restore bool) Source {
	if done, ok := s.complete(); ok {
		return done
	}
	old := s.At
	s.At = nil
	m := rangeRe.FindStringSubmatch(s.Range)
	if m == nil {
		return s
	}
	at := Pin{Page: s.Page, Range: s.Range}
	kept := old != nil && old.Page == s.Page && old.Range == s.Range
	if old != nil && !kept && lost(g, *old) {
		old = nil
	}
	if kept {
		at.Pin = old.Pin
	} else if p, ok := g.Pin(m[1], m[2]); ok {
		at.Pin = p
	} else {
		return s
	}
	at.Cols = map[string]string{}
	for _, l := range s.letters() {
		l = strings.ToUpper(l)
		id, ok := g.ColByName(at.Tab, l)
		if old != nil && old.Page == s.Page && old.Tab == at.Tab && old.Cols[l] != "" {
			id, ok = old.Cols[l], true
		} else if kept && restore {
			ok = false
		}
		if ok {
			at.Cols[l] = id
		} else if !kept {
			return s
		}
	}
	s.At = &at
	return s
}

// lost reports whether the range or a column of the pin is gone, so that its card shows no addresses of now.
func lost(g *sheet.Grid, p Pin) bool {
	_, ok := g.Place(p.Pin)
	for _, id := range p.Cols {
		ok = ok && g.ColNow(p.Tab, id) != ""
	}
	return !ok
}

// placed is a pinned sheet source with the addresses its cells have in g now, and a pin that goes with those.
func (s Source) placed(g *sheet.Grid) (Source, error) {
	if s.At == nil {
		return s, nil
	}
	m := rangeRe.FindStringSubmatch(s.Range)
	p, ok := g.Place(s.At.Pin)
	if m == nil || !ok {
		return s, errLost
	}
	at := *s.At
	at.Cols = nil
	s.Range = p.Range(!strings.Contains(m[2], ":"))
	if m[1] != "" || !p.First {
		s.Range = p.Tab.Name + "!" + s.Range
	}
	at.Range = s.Range
	now := func(letters string) (string, error) {
		if letters == "" {
			return "", nil
		}
		id := s.At.Cols[strings.ToUpper(letters)]
		l := g.ColNow(at.Tab, id)
		if l == "" {
			return "", errLost
		}
		if at.Cols == nil {
			at.Cols = map[string]string{}
		}
		at.Cols[l] = id
		return l, nil
	}
	var errs [2]error
	s.Col, errs[0] = now(s.Col)
	s.Label, errs[1] = now(s.Label)
	err := errors.Join(errs[:]...)
	s.Series = slices.Clone(s.Series)
	for i, l := range s.Series {
		var lost error
		s.Series[i], lost = now(l)
		err = errors.Join(err, lost)
	}
	if err != nil {
		return s, errLost
	}
	s.At = &at
	return s, nil
}

// cells is a pinned source with ids in place of its addresses, to compare two that were pinned at different times.
func (s Source) cells() Source {
	id := func(letters string) string {
		if letters == "" {
			return ""
		}
		return cmp.Or(s.At.Cols[strings.ToUpper(letters)], "?"+letters)
	}
	s.Range = ""
	s.Col, s.Label = id(s.Col), id(s.Label)
	s.Series = slices.Clone(s.Series)
	for i, l := range s.Series {
		s.Series[i] = id(l)
	}
	at := *s.At
	at.Range, at.Cols = "", nil
	s.At = &at
	return s
}

// maxSettled bounds the sheets one batch reads while every other write waits.
const maxSettled = 20

// Settle pins the sheet ranges a member's batch gives by address; an address sent with the pin it was read with keeps its cells. A
// source that names the cells the card has already leaves the stored one as it is; so does the address the card was pinned from, in a
// restore or from one who may not view the sheet.
func Settle(a live.Author, read, page func(name string) ([]live.Record, error), ops []live.Op) ([]live.Op, error) {
	if !slices.ContainsFunc(ops, func(o live.Op) bool { return o.Coll == "cards" && sheetSource(given(o)) != nil }) {
		return ops, nil
	}
	recs, err := read("cards")
	if err != nil {
		return nil, err
	}
	stored := map[string]json.RawMessage{}
	for _, r := range recs {
		stored[r.ID] = given(live.Op{Data: r.Data})
	}
	grids := map[string]*sheet.Grid{}
	out := slices.Clone(ops)
	for i, o := range out {
		if o.Coll != "cards" {
			continue
		}
		raw := given(o)
		if s, old := sheetSource(raw), sheetSource(stored[o.ID]); s != nil && (s.At == nil || !a.Restore) {
			g, read := grids[s.Page]
			if _, ok := s.complete(); !ok && !read {
				if len(grids) == maxSettled && !a.Restore && !a.Upkeep {
					return nil, errTooMany
				}
				if len(grids) < maxSettled {
					recs, err := page(s.Page)
					if err != nil {
						return nil, err
					}
					if len(recs) > 0 {
						g = sheet.Load(recs)
					}
					grids[s.Page] = g
				}
			}
			if raw, err = settled(*s, old, stored[o.ID], g, a.Restore); err != nil {
				return nil, err
			}
			if out[i], err = withSource(o, raw); err != nil {
				return nil, err
			}
		}
		if o.Op != "patch" || o.Fields["source"] != nil {
			stored[o.ID] = raw
		}
	}
	return out, nil
}

func sheetSource(raw json.RawMessage) *Source {
	var s *Source
	if json.Unmarshal(raw, &s) != nil || s == nil || s.Kind != sheet.Kind.Name || !ValidRange(s.Range) {
		return nil
	}
	return s
}

func (s Source) inTab() Source {
	s.Range = s.Range[strings.LastIndex(s.Range, "!")+1:]
	return s
}

func (s Source) sameAddress(other Source) bool {
	s.At, other.At = nil, nil
	return equalSource(&s, &other)
}

func given(o live.Op) json.RawMessage {
	if o.Op == "patch" {
		return o.Fields["source"]
	}
	var c struct{ Source json.RawMessage }
	_ = json.Unmarshal(o.Data, &c)
	return c.Source
}

func withSource(o live.Op, raw json.RawMessage) (live.Op, error) {
	if o.Op == "patch" {
		o.Fields = maps.Clone(o.Fields)
		o.Fields["source"] = raw
		return o, nil
	}
	var d map[string]json.RawMessage
	err := json.Unmarshal(o.Data, &d)
	if err == nil {
		d["source"] = raw
		o.Data, err = json.Marshal(d)
	}
	return o, err
}

func settled(s Source, old *Source, stored json.RawMessage, g *sheet.Grid, restore bool) (json.RawMessage, error) {
	if equalSource(old, &s) {
		return stored, nil
	}
	if old != nil && s.At == nil && (restore || g == nil || old.At == nil) && s.sameAddress(*old) {
		return stored, nil
	}
	if restore && s.At == nil && old != nil && old.At != nil && old.Page == s.Page && old.Range == s.Range {
		s.At = old.At
	}
	if g != nil {
		s = s.pinned(g, restore)
	} else if done, ok := s.complete(); ok {
		s = done
	} else {
		s.At = nil
	}
	if old != nil && old.Page == s.Page && old.At != nil && s.At != nil {
		was, is := old.cells(), s.cells()
		if equalSource(&was, &is) {
			return stored, nil
		}
		if g != nil {
			was, err1 := old.placed(g)
			is, err2 := s.placed(g)
			if err1 == nil && err2 == nil && was.At.Tab == is.At.Tab && was.inTab().sameAddress(is.inTab()) {
				return stored, nil
			}
		}
	}
	return json.Marshal(s)
}

// reached is s pinned again when the sheet has grown to an end its pin only counts to, and else s.
func (s Source) reached(g *sheet.Grid) Source {
	now, err := s.placed(g)
	if err != nil || s.At == nil || s.At.OverR+s.At.OverC == 0 {
		return s
	}
	now.At = nil
	now = now.pinned(g, false)
	if now.At == nil || (now.At.OverR == 0) == (s.At.OverR == 0) && (now.At.OverC == 0) == (s.At.OverC == 0) {
		return s
	}
	return now
}

// pin stores the pins of cards that have none, such as those of a page just made from a file, and of ranges whose end has come to exist,
// from sheets the reader may view.
func (s *Service) pin(ctx context.Context, pageID string, d *Dashboard, read Reader) {
	type change struct{ from, to Source }
	pins := map[string]change{}
	for _, c := range d.Cards {
		if c.Source == nil || c.Source.Kind != sheet.Kind.Name || c.Source.At != nil && c.Source.At.OverR+c.Source.At.OverC == 0 {
			continue
		}
		_, data, err := read(c.Source.Page, c.Source.Kind, c.By)
		if err != nil {
			continue
		}
		g := data.sheet().Grid()
		to := c.Source.reached(g)
		if to.At == nil {
			to = to.pinned(g, false)
		}
		if to.At != nil && !equalSource(c.Source, &to) {
			pins[c.ID] = change{*c.Source, to}
		}
	}
	if len(pins) == 0 {
		return
	}
	_, err := s.srv.Maintain(ctx, pageID, Kind.Name, len(pins), func(_ int64, recs []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for _, c := range Load(recs).Cards {
			p, ok := pins[c.ID]
			if !ok || !equalSource(c.Source, &p.from) {
				continue
			}
			raw, err := json.Marshal(p.to)
			if err != nil {
				return nil, err
			}
			ops = append(ops, live.Op{Op: "patch", Coll: "cards", ID: c.ID, Fields: map[string]json.RawMessage{"source": raw}})
		}
		return ops, nil
	})
	if err != nil {
		log.Printf("dashboard %s: pin ranges: %v", pageID, err)
	}
}
