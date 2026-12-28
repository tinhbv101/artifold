package goals

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

type source struct {
	page, kind string
	data       *dashboard.Data
	sheet      *sheet.Grid
	db         *livedb.DB
	board      *tasks.Board
	err        error
}

func newSource(page, kind string, records []live.Record, at time.Time) *source {
	src := &source{page: page, kind: kind, data: dashboard.NewData(records, at)}
	switch kind {
	case sheet.Kind.Name:
		src.sheet = sheet.Load(records)
	case livedb.Kind.Name:
		src.db = livedb.Load(records)
	case tasks.Kind.Name:
		src.board = tasks.Load(records)
	}
	return src
}

func (src *source) cell(p Place, address string) (Place, bool) {
	tabs := src.sheet.Tabs()
	if len(tabs) == 0 {
		return p, false
	}
	tab, at := tabs[0], address
	if name, cell, named := strings.Cut(address, "!"); named {
		if tab, named = src.sheet.TabByName(name); !named {
			return p, false
		}
		at = cell
	}
	var err error
	p.Tab = tab.ID
	p.Row, p.Col, err = src.sheet.Parse(tab.ID, at)
	return p, err == nil
}

func (src *source) find(p Place) (Place, error) {
	if src.sheet != nil {
		tabs := src.sheet.Tabs()
		i := slices.IndexFunc(tabs, func(t sheet.Tab) bool { return t.ID == p.Tab })
		if i < 0 {
			return p, placeError(CellGone)
		}
		if first, ok := src.sheet.TabByName(tabs[i].Name); !ok || first.ID != p.Tab {
			return p, placeError(Unreadable)
		}
		at := src.sheet.A1(p.Tab, p.Row, p.Col)
		if at == "" {
			return p, placeError(CellGone)
		}
		p.TabName, p.Cell = tabs[i].Name, at
		return p, nil
	}
	if p.Agg == Sum {
		c, ok := src.db.Prop(p.Column)
		if !ok || c.Type != "number" {
			return p, placeError(ColumnGone)
		}
		p.ColumnName = c.Name
	}
	if p.View != "" {
		i := slices.IndexFunc(src.db.Views(), func(v livedb.View) bool { return v.ID == p.View })
		if i < 0 {
			return p, placeError(ViewGone)
		}
		view := src.db.Views()[i]
		if slices.ContainsFunc(view.Filters, func(f livedb.Filter) bool { return !src.fits(f) }) {
			return p, placeError(FilterGone)
		}
		types := map[string]string{}
		for _, f := range view.Filters {
			if c, ok := src.db.Prop(f.Prop); ok {
				types[f.Prop] = c.Type
			}
		}
		if p.retyped(types) {
			return p, placeError(FilterGone)
		}
		p.ViewName, p.Filters = view.Name, types
	}
	return p, nil
}

func (src *source) fits(f livedb.Filter) bool {
	if f.Prop == "title" {
		return f.Op != "checked" && f.Op != "unchecked"
	}
	c, ok := src.db.Prop(f.Prop)
	if !ok || c.Type == "relation" || c.Type == "rollup" {
		return false
	}
	if f.Op == "empty" || f.Op == "notempty" {
		return true
	}
	if onOff := f.Op == "checked" || f.Op == "unchecked"; onOff || c.Type == "checkbox" {
		return onOff && c.Type == "checkbox"
	}
	value := strings.Trim(string(f.Val), `"`)
	_ = json.Unmarshal(f.Val, &value)
	if value == "" || f.Op == "contains" {
		return true
	}
	switch c.Type {
	case "select", "multi":
		_, ok = c.Option(value)
		return ok
	case "number", "person":
		_, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
		return err == nil
	}
	return true
}

func (src *source) read(ctx context.Context, p Place) (*float64, error) {
	if src.board != nil {
		done, all := src.board.DoneCount()
		if all == 0 {
			return nil, nil
		}
		v := 100 * float64(done) / float64(all)
		return &v, nil
	}
	release, err := sheet.AcquireRead(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	only := func(id, _ string, _ int64) (string, *dashboard.Data, error) {
		if id != src.page {
			return "", nil, pages.ErrForbidden
		}
		return "", src.data, nil
	}
	card := dashboard.Card{ID: "v", Type: "kpi", W: 1, H: 1, Source: &dashboard.Source{Page: src.page, Kind: p.Kind, Range: p.Address(), View: p.View, Agg: cmp.Or(p.Agg, Sum), Col: p.Column}}
	out := dashboard.Compute(ctx, only, &dashboard.Dashboard{Cards: []dashboard.Card{card}}, nil)["v"]
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case out.Error == sheet.ErrHeavy.Error():
		return nil, sheet.ErrHeavy
	case out.Denied || out.Error != "":
		return nil, placeError(Unreadable)
	case out.Value == nil && p.Agg == Sum:
		return new(float64), nil
	}
	return out.Value, nil
}

func (src *source) number(ctx context.Context, p Place) (value *float64, now Place, err error) {
	if src.board == nil {
		if p, err = src.find(p); err != nil {
			return nil, p, err
		}
	}
	v, err := src.read(ctx, p)
	if value = usable(v); err == nil && v != nil && value == nil {
		err = placeError(TooLarge)
	}
	return value, p, err
}
