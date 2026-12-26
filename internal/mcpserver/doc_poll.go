package mcpserver

import (
	"context"
	"errors"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/doc"
)

const pollReadDesc = " A block with poll is a poll: question, choices (id, text) and settings; votes, voters and voted_by come with it only when results are shown to you (results: voted = after your own vote, now, or closed)." +
	" In the Markdown it is a quote: > [!POLL multiple anonymous results=now|closed public closes=2026-12-31T17:00:00Z], then the question, then one > - line for each choice."

const pollWriteDesc = " A poll is a quote with poll {question, choices: [{id?, text}] (2-10, all different), multiple?, anonymous?, results?: voted|now|closed, public? (public readers see results), closes? (time, RFC 3339)}, in insert or update, or the Markdown form doc_read shows;" +
	" an update replaces the whole poll, and a choice keeps its votes by its id, else by its words. Once there are votes the poll keeps them only while it stays what the voters saw: words may be corrected (readers are then told; no choice may take the words another one had), results shown later, closes moved later or to now (then it stays closed) or set for the first time when results is now, anonymous or multiple turned on, public turned off." +
	" Any other change, and deleting or rewriting the poll away, is refused unless clear_votes: true deletes every vote: ask the user first. You cannot vote."

// DocPollChoice is one answer of a poll; Votes and VotedBy are set only when results are shown to the caller.
type DocPollChoice struct {
	ID      string   `json:"id,omitempty"`
	Text    string   `json:"text"`
	Votes   *int     `json:"votes,omitempty"`
	VotedBy []string `json:"voted_by,omitempty"`
}

type DocPollOut struct {
	Question  string          `json:"question"`
	Choices   []DocPollChoice `json:"choices"`
	Multiple  bool            `json:"multiple,omitempty"`
	Anonymous bool            `json:"anonymous,omitempty"`
	Results   string          `json:"results" jsonschema:"when results are shown: voted (after one's own vote), now or closed"`
	Public    bool            `json:"public,omitempty" jsonschema:"readers of a public link or a site see results too"`
	Closes    string          `json:"closes,omitempty"`
	Closed    bool            `json:"closed,omitempty"`
	// VotesCleared is told to everyone, without a name.
	VotesCleared string `json:"votes_cleared,omitempty" jsonschema:"when its votes were last deleted, until people vote again"`
	Edited       bool   `json:"edited,omitempty" jsonschema:"its words were changed after the first vote"`
	Voters       *int   `json:"voters,omitempty"`
}

type DocPollChoiceIn struct {
	ID   string `json:"id,omitempty" jsonschema:"of a choice that stays, from doc_read"`
	Text string `json:"text"`
}

type DocPollIn struct {
	Question  string            `json:"question"`
	Choices   []DocPollChoiceIn `json:"choices"`
	Multiple  bool              `json:"multiple,omitempty"`
	Anonymous bool              `json:"anonymous,omitempty"`
	Results   string            `json:"results,omitempty" jsonschema:"voted (default), now or closed"`
	Public    bool              `json:"public,omitempty"`
	Closes    string            `json:"closes,omitempty" jsonschema:"RFC 3339 time"`
}

// WithPolls lets doc_read show the results of polls.
func WithPolls(p *doc.Polls) Option { return func(h *handler) { h.polls = p } }

func pollOut(p *doc.Poll) *DocPollOut {
	if p == nil {
		return nil
	}
	o := &DocPollOut{Question: p.Q, Multiple: p.Multi == 1, Anonymous: p.Anon == 1, Results: p.Show, Public: p.Public == 1}
	if o.Results == "" {
		o.Results = "voted"
	}
	if p.Close > 0 {
		o.Closes, o.Closed = unixTime(p.Close), time.Now().Unix() >= p.Close
	}
	for _, c := range p.Choices {
		o.Choices = append(o.Choices, DocPollChoice{ID: c.ID, Text: c.T})
	}
	return o
}

func (h *handler) pollResults(ctx context.Context, uid int64, page string, blocks []DocBlockOut) error {
	if h.polls == nil {
		return nil
	}
	var got doc.PollsOut
	for _, b := range blocks {
		if b.Poll == nil {
			continue
		}
		if got.Polls == nil {
			var err error
			if got, err = h.polls.Results(ctx, live.PollAsk{Page: page, UID: uid}); err != nil {
				return err
			}
		}
		r, ok := got.Polls[b.ID]
		if !ok {
			continue
		}
		b.Poll.Anonymous, b.Poll.Closed, b.Poll.Edited = r.Anon, !r.Open, r.Edited
		if r.Cleared > 0 {
			b.Poll.VotesCleared = unixTime(r.Cleared)
		}
		if r.Result == nil {
			continue
		}
		b.Poll.Voters = &r.Result.Voters
		for i, c := range b.Poll.Choices {
			n := r.Result.Counts[c.ID]
			b.Poll.Choices[i].Votes, b.Poll.Choices[i].VotedBy = &n, r.Result.Names[c.ID]
		}
	}
	return nil
}

func (e *docEdit) poll(in *DocPollIn, old *doc.Poll) (*doc.Poll, error) {
	p := &doc.Poll{Q: in.Question, Multi: flag(in.Multiple), Anon: flag(in.Anonymous), Public: flag(in.Public)}
	switch in.Results {
	case "", "voted":
	case "now", "closed":
		p.Show = in.Results
	default:
		return nil, errors.New("results chỉ nhận voted, now hoặc closed")
	}
	if in.Closes != "" {
		at, err := time.Parse(time.RFC3339, in.Closes)
		if err != nil || at.Unix() <= 0 {
			return nil, errors.New("closes phải là thời điểm dạng RFC 3339, ví dụ 2026-12-31T17:00:00Z")
		}
		p.Close = at.Unix()
	}
	for _, c := range in.Choices {
		p.Choices = append(p.Choices, doc.Choice{ID: c.ID, T: c.Text})
	}
	if old == nil {
		old = &doc.Poll{}
	}
	return p.KeepIDs(old, e.ids), nil
}

func (e *docEdit) setPoll(b *doc.Block, up *DocUpdate) error {
	if up.Poll == nil {
		if b.Poll != nil && up.Text != nil {
			return errors.New("khối bình chọn sửa bằng trường poll, không bằng text")
		}
		return nil
	}
	p, err := e.poll(up.Poll, b.Poll)
	if err == nil {
		b.Type, b.Poll, b.Runs = "quote", p, p.Runs()
	}
	return err
}

// keepPoll gives a poll of a rewritten text the block of the old poll with the same question, so its votes stay with it.
func keepPoll(b *doc.Block, old []doc.Block, used map[string]bool, ids func() string) bool {
	for _, o := range old {
		if b.Poll != nil && o.Poll != nil && o.Poll.Q == b.Poll.Q && !used[o.ID] {
			used[o.ID] = true
			for i := range b.Poll.Choices {
				b.Poll.Choices[i].ID = ""
			}
			b.ID, b.Poll = o.ID, b.Poll.KeepIDs(o.Poll, ids)
			return true
		}
	}
	return false
}
