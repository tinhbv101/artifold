package mcpserver

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"

	"teampages/internal/live"
)

const boardRetro = " Retro (colls retro and votes, private to members): set retro id board {round, votes: 1-20 per person, open: 1} starts a vote round;" +
	" patch {open: null, revealed: 1} ends it; {hide: 1} turns on hidden writing; timer: {dur, left} in ms, {run: 1} starts it (the server stamps ends, unix ms)." +
	" Your own votes are votes id u<your user id> {round, items: {element id: count}} (uid stamped, at most the round's votes in all, only while open)." +
	" An element with hidden (stamped to its writer's user id) is shown blurred to other members and never to public links until patched {hidden: null}." +
	" board_read gives vote counts per element under retro only after the round is revealed (before that, only your own votes), never who voted."

type BoardRetroOut struct {
	Round    string            `json:"round,omitempty"`
	Votes    int               `json:"votes_per_person,omitempty"`
	Open     bool              `json:"open"`
	Revealed bool              `json:"revealed"`
	Hide     bool              `json:"hidden_writing"`
	Voters   int               `json:"voters"`
	Results  []BoardVoteResult `json:"results" jsonschema:"elements with votes in the current round, most votes first; empty until the round is revealed"`
	MyVotes  map[string]int    `json:"my_votes,omitempty" jsonschema:"your own votes in the current round, element id to count"`
}

type BoardVoteResult struct {
	ID    string `json:"id"`
	Votes int    `json:"votes"`
	Text  string `json:"text,omitempty"`
}

func retroOut(recs []live.Record, uid int64) *BoardRetroOut {
	var st struct {
		Round    string `json:"round"`
		Votes    int    `json:"votes"`
		Open     int    `json:"open"`
		Revealed int    `json:"revealed"`
		Hide     int    `json:"hide"`
	}
	found := false
	for _, r := range recs {
		if r.Coll == "retro" && r.ID == "board" && !r.Deleted {
			found = json.Unmarshal(r.Data, &st) == nil
		}
	}
	if !found {
		return nil
	}
	out := &BoardRetroOut{Round: st.Round, Votes: st.Votes, Open: st.Open == 1, Revealed: st.Revealed == 1, Hide: st.Hide == 1, Results: []BoardVoteResult{}}
	counts := map[string]int{}
	for _, r := range recs {
		var v struct {
			Round string         `json:"round"`
			Items map[string]int `json:"items"`
		}
		if r.Coll != "votes" || r.Deleted || json.Unmarshal(r.Data, &v) != nil || st.Round == "" || v.Round != st.Round {
			continue
		}
		out.Voters++
		if r.ID == "u"+strconv.FormatInt(uid, 10) && len(v.Items) > 0 {
			out.MyVotes = v.Items
		}
		for id, n := range v.Items {
			counts[id] += n
		}
	}
	if !out.Revealed {
		return out
	}
	texts := map[string]string{}
	for _, r := range recs {
		var el struct {
			Text string `json:"text"`
		}
		if r.Coll == "elements" && !r.Deleted && counts[r.ID] > 0 && json.Unmarshal(r.Data, &el) == nil {
			texts[r.ID] = el.Text
		}
	}
	for id, n := range counts {
		out.Results = append(out.Results, BoardVoteResult{ID: id, Votes: n, Text: texts[id]})
	}
	slices.SortFunc(out.Results, func(a, b BoardVoteResult) int { return cmp.Or(cmp.Compare(b.Votes, a.Votes), cmp.Compare(a.ID, b.ID)) })
	return out
}
