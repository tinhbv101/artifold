package doc

import (
	"encoding/json"
	"maps"
	"regexp"
	"strings"

	"teampages/internal/live"
)

// DecisionTone is the tone that makes a quote a decision; who then says who decided and due the day.
const DecisionTone = "decision"

// Statuses of a decision; one without a status is decided.
const (
	Proposed = "proposed"
	Decided  = "decided"
	Replaced = "replaced"
)

// Statuses lists them in display order.
var Statuses = []string{Proposed, Decided, Replaced}

var (
	newerRe    = regexp.MustCompile(`^([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12})?#([A-Za-z0-9_.~:@+-]{1,40})$`)
	newerURLRe = regexp.MustCompile(`^(?:(?:https?://[^/\s]+)?/a/([0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}))?#block=([A-Za-z0-9_.~:@+-]{1,40})$`)
)

const replacedBy = "replaced by "

// IsDecision reports whether b is a decision now, not only a block that still carries the fields of one.
func (b Block) IsDecision() bool { return b.Type == "quote" && b.Tone == DecisionTone && b.Poll == nil }

// StatusNow is the status of a decision, decided when none was given.
func (b Block) StatusNow() string {
	if b.Status == "" {
		return Decided
	}
	return b.Status
}

// WithoutDecision drops the fields that only a decision has a use for.
func (b Block) WithoutDecision() Block {
	b.Who, b.Due, b.Status, b.Newer = 0, "", "", ""
	return b
}

// ParseNewer reads the link to a newer decision as stored ("#block" on the same page, "page#block") or as an address with #block=.
func ParseNewer(s string) (string, bool) {
	if newerRe.MatchString(s) {
		return s, true
	}
	if m := newerURLRe.FindStringSubmatch(s); m != nil {
		return m[1] + "#" + m[2], true
	}
	return "", false
}

// SplitNewer returns the page and the block a stored link points to; own is the page the link stands on.
func SplitNewer(own, newer string) (page, block string) {
	page, block, _ = strings.Cut(newer, "#")
	if page == "" && block != "" {
		page = own
	}
	return page, block
}

// NewerAddress writes a stored link to a newer decision the way ParseNewer and people read it.
func NewerAddress(newer string) string {
	page, block, _ := strings.Cut(newer, "#")
	if page != "" {
		page = "/a/" + page
	}
	return page + "#block=" + block
}

func decisionText(b Block, text string, people People) string {
	text = escapeFacts(text)
	var facts []string
	if b.Who != 0 {
		facts = append(facts, "@"+people.token(b.Who))
	}
	for _, s := range []string{b.Due, b.Status} {
		if s != "" {
			facts = append(facts, s)
		}
	}
	if b.Newer != "" {
		facts = append(facts, replacedBy+NewerAddress(b.Newer))
	}
	if len(facts) == 0 {
		return text
	}
	line := "(" + strings.Join(facts, ", ") + ")"
	if text == "" {
		return line
	}
	return line + "\n" + text
}

// Notes says what a reader of Markdown left out: the names that fit nobody and the links that point to no decision.
type Notes struct {
	Names []string
	Links int
}

// Shorten writes a link to a decision of page itself as one inside the page.
func Shorten(page, newer string) string {
	if in, block, _ := strings.Cut(newer, "#"); in != "" && in == page {
		return "#" + block
	}
	return newer
}

func dropOwnLinks(blocks []Block, notes *Notes) {
	for i, b := range blocks {
		if strings.HasPrefix(b.Newer, "#") {
			blocks[i].Newer = ""
			notes.Links++
		}
	}
}

func apartFromTasks(op live.Op, old, merged map[string]json.RawMessage) map[string]json.RawMessage {
	if op.Op != "patch" || old == nil || merged == nil || str(old["type"]) == "check" {
		return merged
	}
	was := str(old["type"]) == "quote" && str(old["tone"]) == DecisionTone
	is := str(merged["type"]) == "quote" && str(merged["tone"]) == DecisionTone
	out := maps.Clone(merged)
	switch {
	case str(merged["type"]) == "check" && (was || old["status"] != nil || old["newer"] != nil):
		for _, k := range []string{"who", "due", "status", "newer"} {
			if _, named := op.Fields[k]; !named {
				delete(out, k)
			}
		}
	case was && !is && merged["status"] == nil && (merged["who"] != nil || merged["due"] != nil):
		out["status"] = json.RawMessage(`"` + Decided + `"`)
	}
	return out
}

func withoutPrivate(r live.Record) live.Record {
	d := rawBlock(r.Data)
	if !dropPrivate(d) {
		return r
	}
	if data, err := json.Marshal(d); err == nil {
		r.Data = data
	}
	return r
}

func dropPrivate(d map[string]json.RawMessage) bool {
	n := len(d)
	delete(d, "who")
	if page, _ := SplitNewer("", str(d["newer"])); page != "" {
		delete(d, "newer")
	}
	return len(d) != n
}

// Unbound is what a team template keeps of a block's fields: nobody's name and no link to another page.
func Unbound(d map[string]json.RawMessage) { dropPrivate(d) }
