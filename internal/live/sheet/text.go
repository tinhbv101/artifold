package sheet

import (
	"fmt"
	"strconv"

	"teampages/internal/live"
)

// Text is each tab's name, then its cell inputs as typed, row by row.
func Text(recs []live.Record) string {
	g := Load(recs)
	var parts []string
	for _, t := range g.Tabs() {
		parts = append(parts, t.Name)
		for _, rid := range g.rows[t.ID].ids {
			for _, cid := range g.cols[t.ID].ids {
				switch v := g.inputs[rid][cid].(type) {
				case nil:
				case string:
					parts = append(parts, v)
				case float64:
					parts = append(parts, strconv.FormatFloat(v, 'f', -1, 64))
				default:
					parts = append(parts, fmt.Sprint(v))
				}
			}
		}
	}
	return live.JoinText(parts)
}
