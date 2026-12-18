package main

import (
	"encoding/json"

	"teampages/internal/live"
)

func boardCommentText(recs []live.Record) string {
	var parts []string
	for _, r := range recs {
		var c struct {
			Text string `json:"text"`
			Gone int    `json:"gone"`
		}
		if r.Coll != "comments" || r.Deleted || json.Unmarshal(r.Data, &c) != nil || c.Gone == 1 {
			continue
		}
		parts = append(parts, c.Text)
	}
	return live.JoinText(parts)
}
