package db

import (
	"encoding/json"
	"fmt"
	"log"
	"strings"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

type seedFile struct {
	Props []struct {
		Name    string   `json:"name"`
		Type    string   `json:"type"`
		Options []string `json:"options"`
	} `json:"props"`
	Rows []struct {
		Title  string                     `json:"title"`
		Values map[string]json.RawMessage `json:"values"`
		Body   string                     `json:"body"`
	} `json:"rows"`
	Views []struct {
		Name  string `json:"name"`
		Type  string `json:"type"`
		Group string `json:"group"`
		Date  string `json:"date"`
	} `json:"views"`
}

type seeder struct {
	ops []live.Op
	err error
}

func (s *seeder) add(coll, id string, v any) {
	data, err := doc.Marshal(v)
	if err != nil && s.err == nil {
		s.err = err
	}
	s.ops = append(s.ops, live.Op{Op: "set", Coll: coll, ID: id, Data: data})
}

// ParseSeed reads db.json ({props: [{name, type, options?: [names]}], rows: [{title, values: {prop name: value}, body?: markdown}],
// views: [{name, type, group?, date?: prop name}]}); a table view always comes first. nil or broken gives an empty database.
func ParseSeed(b []byte) ([]live.Op, error) {
	var f seedFile
	if b != nil {
		if err := json.Unmarshal(b, &f); err != nil {
			log.Printf("db.json: %v; seeding an empty database", err)
			f = seedFile{}
		}
	}
	s := &seeder{}
	props := map[string]Prop{}
	keys, err := sheet.NKeysBetween("", "", len(f.Props))
	if err != nil {
		return nil, err
	}
	for i, sp := range f.Props {
		p := Prop{ID: fmt.Sprint("p", i+1), At: keys[i], Name: sp.Name, Type: sp.Type}
		for j, name := range sp.Options {
			p.Options = append(p.Options, Option{ID: fmt.Sprint("o", j+1), Name: name, Color: Colors[(j+1)%len(Colors)]})
		}
		props[sp.Name] = p
		s.add("props", p.ID, p)
	}
	rowKeys, err := sheet.NKeysBetween("", "", len(f.Rows))
	if err != nil {
		return nil, err
	}
	for i, sr := range f.Rows {
		id := fmt.Sprint("r", i+1)
		row := map[string]any{"at": rowKeys[i], TitleProp: sr.Title}
		for name, raw := range sr.Values {
			if p, ok := props[name]; ok {
				if v, ok := seedValue(p, raw); ok {
					row[p.ID] = v
				}
			}
		}
		s.add("rows", id, row)
		seedBody(s, id, sr.Body)
	}
	views := []View{{ID: "v1", Name: "Bảng", Type: "table"}}
	for i, sv := range f.Views {
		views = append(views, View{ID: fmt.Sprint("v", i+2), Name: sv.Name, Type: sv.Type, Group: props[sv.Group].ID, Date: props[sv.Date].ID})
	}
	viewKeys, err := sheet.NKeysBetween("", "", len(views))
	if err != nil {
		return nil, err
	}
	for i, v := range views {
		v.At = viewKeys[i]
		s.add("views", v.ID, v)
	}
	return s.ops, s.err
}

func seedValue(p Prop, raw json.RawMessage) (any, bool) {
	switch p.Type {
	case "select", "multi":
		var names []string
		if json.Unmarshal(raw, &names) != nil {
			names = []string{str(raw)}
		}
		var out []string
		for _, n := range names {
			for _, o := range p.Options {
				if strings.EqualFold(o.Name, n) {
					out = append(out, o.ID)
				}
			}
		}
		if len(out) == 0 {
			return nil, false
		}
		if p.Type == "select" {
			return out[0], true
		}
		return out, true
	case "number":
		var f float64
		return f, json.Unmarshal(raw, &f) == nil
	case "checkbox":
		var on bool
		return 1, json.Unmarshal(raw, &on) == nil && on
	case "text", "url", "date":
		v := str(raw)
		return v, v != ""
	}
	return nil, false
}

func seedBody(s *seeder, row, md string) {
	blocks := doc.FromMarkdown(md)
	keys, err := sheet.NKeysBetween("", "", len(blocks))
	if err != nil {
		s.err = err
		return
	}
	for i, b := range blocks {
		b.At = keys[i]
		s.add("body", fmt.Sprintf("%s-b%d", row, i+1), bodyBlock{Block: b, Row: row})
	}
}
