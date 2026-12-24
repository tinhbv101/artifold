package tasks

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
)

type seedFile struct {
	Columns []Column `json:"columns"`
	Labels  []Label  `json:"labels"`
	Cards   []struct {
		Column    int      `json:"column"`
		Title     string   `json:"title"`
		Desc      string   `json:"desc"`
		Labels    []string `json:"labels"`
		Checklist []string `json:"checklist"`
		Due       string   `json:"due"`
		Estimate  float64  `json:"estimate"`
	} `json:"cards"`
}

var doneFlag = 1

var defaultColumns = []Column{{Title: "Cần làm"}, {Title: "Đang làm", Color: "yellow"}, {Title: "Xong", Color: "green"}}

// ParseSeed reads tasks.json ({columns, labels, cards}; a card's column is an index); nil or broken gives three empty columns.
func ParseSeed(b []byte) ([]live.Op, error) {
	var f seedFile
	if b != nil {
		if err := json.Unmarshal(b, &f); err != nil {
			log.Printf("tasks.json: %v; seeding an empty board", err)
			f = seedFile{}
		}
	}
	if len(f.Columns) == 0 {
		f.Columns = defaultColumns
	}
	var ops []live.Op
	add := func(coll, id string, v any) error {
		data, err := doc.Marshal(v)
		ops = append(ops, live.Op{Op: "set", Coll: coll, ID: id, Data: data})
		return err
	}
	colKeys, err := sheet.NKeysBetween("", "", len(f.Columns))
	if err != nil {
		return nil, err
	}
	for i, c := range f.Columns {
		c.At = colKeys[i]
		if c.Done == nil && c.IsDone() {
			c.Done = &doneFlag
		}
		if err := add("columns", fmt.Sprint("col", i+1), c); err != nil {
			return nil, err
		}
	}
	labelID := map[string]string{}
	for i, l := range f.Labels {
		labelID[l.Name] = fmt.Sprint("lb", i+1)
		if err := add("labels", labelID[l.Name], l); err != nil {
			return nil, err
		}
	}
	last := map[int]string{}
	for i, s := range f.Cards {
		col := min(max(s.Column, 0), len(f.Columns)-1)
		at, err := sheet.KeyBetween(last[col], "")
		if err != nil {
			return nil, err
		}
		last[col] = at
		c := Card{Column: fmt.Sprint("col", col+1), At: at, Title: s.Title, Desc: doc.ParseInline(s.Desc), Due: s.Due, Estimate: s.Estimate}
		for _, name := range s.Labels {
			if id, ok := labelID[name]; ok {
				c.Labels = append(c.Labels, id)
			}
		}
		for _, t := range s.Checklist {
			c.Checklist = append(c.Checklist, Check{T: t})
		}
		if err := add("cards", fmt.Sprint("card", i+1), c); err != nil {
			return nil, err
		}
	}
	return ops, nil
}

// Due is one card whose reminder is due, with who to remind.
type Due struct {
	Card, Title, Due string
	Assignees        []int64
}

// DueSoon lists assigned cards due the day after now's local date.
func DueSoon(recs []live.Record, now time.Time) []Due {
	tomorrow := now.AddDate(0, 0, 1).Format(DateLayout)
	b := Load(recs)
	var out []Due
	for _, col := range b.columns {
		if col.IsDone() {
			continue
		}
		for _, c := range b.cards[col.ID] {
			if c.Due == tomorrow && len(c.Assignees) > 0 {
				out = append(out, Due{Card: c.ID, Title: c.Title, Due: c.Due, Assignees: c.Assignees})
			}
		}
	}
	return out
}

// Assigned maps each card record in recs to its assignees; a deleted card maps to nil.
func Assigned(recs []live.Record) map[string][]int64 {
	out := map[string][]int64{}
	for _, r := range recs {
		if r.Coll != "cards" {
			continue
		}
		var c Card
		if !r.Deleted {
			_ = json.Unmarshal(r.Data, &c)
		}
		out[r.ID] = c.Assignees
	}
	return out
}
