package mcpserver

import (
	"cmp"
	"encoding/json"
	"slices"

	"teampages/internal/live"
)

const boardComments = " Comments (coll comments, private to members; by, uid and at are stamped by the server):" +
	" a thread is set {x, y, text} at a board point, or {el, x, y, text} pinned to element el with x, y as 0-1 fractions of its box (follows the element);" +
	" a reply is set {parent: thread id, text}; text 1-2,000 chars, @name mentions notify; patch {resolved: 1} or {resolved: null} closes or reopens a thread;" +
	" patch {text} edits and {gone: 1} removes your own (never delete). board_read lists the open threads."

type BoardReplyOut struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	By   string `json:"by"`
	At   int64  `json:"at"`
}

type BoardThreadOut struct {
	BoardReplyOut
	X       float64         `json:"x"`
	Y       float64         `json:"y"`
	El      string          `json:"el,omitempty" jsonschema:"element the pin follows; x, y are fractions of its box"`
	Replies []BoardReplyOut `json:"replies"`
}

type boardComment struct {
	Text     string  `json:"text"`
	By       string  `json:"by"`
	At       int64   `json:"at"`
	X        float64 `json:"x"`
	Y        float64 `json:"y"`
	El       string  `json:"el"`
	Parent   string  `json:"parent"`
	Resolved int     `json:"resolved"`
	Gone     int     `json:"gone"`
}

func openThreads(recs []live.Record) []BoardThreadOut {
	out := []BoardThreadOut{}
	replies := map[string][]BoardReplyOut{}
	for _, r := range recs {
		var c boardComment
		if r.Coll != "comments" || r.Deleted || json.Unmarshal(r.Data, &c) != nil || c.Gone == 1 {
			continue
		}
		base := BoardReplyOut{ID: r.ID, Text: c.Text, By: c.By, At: c.At}
		switch {
		case c.Parent != "":
			replies[c.Parent] = append(replies[c.Parent], base)
		case c.Resolved != 1:
			out = append(out, BoardThreadOut{BoardReplyOut: base, X: c.X, Y: c.Y, El: c.El})
		}
	}
	byTime := func(a, b BoardReplyOut) int { return cmp.Or(cmp.Compare(a.At, b.At), cmp.Compare(a.ID, b.ID)) }
	slices.SortFunc(out, func(a, b BoardThreadOut) int { return byTime(a.BoardReplyOut, b.BoardReplyOut) })
	for i := range out {
		out[i].Replies = append([]BoardReplyOut{}, replies[out[i].ID]...)
		slices.SortFunc(out[i].Replies, byTime)
	}
	return out
}
