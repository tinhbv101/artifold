package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live/doc"
	"teampages/internal/pages"
)

const decisionsDesc = "List the decisions recorded in the documents your user can open now, the newest day first: text, status (proposed, decided or replaced), day, who decided, and the decision that replaced it when your user can open that one too." +
	" A decision in a private draft or in a suggestion that was not accepted is not listed. more is true when the limit cut some off. Record or change one with doc_write: a quote with tone decision."

const decisionReadDesc = " A quote with tone decision is a decision: status (proposed, decided or replaced; decided when absent), decided_by (e-mail of one person), day (YYYY-MM-DD) and replaced_by (#block=<id> on this page or /a/<page>#block=<id>)." +
	" In the Markdown they stand on the line after > [!DECISION], e.g. > (@name, 2026-12-31, replaced, replaced by #block=b1), each part optional; keep that line to keep them. decided_by_lost means that person can no longer open the page. The tool decisions lists those of every page."

const decisionWriteDesc = " A quote with tone decision (Markdown > [!DECISION]) records a decision and takes status, decided_by (one person who can view the page, by e-mail), day (YYYY-MM-DD) and replaced_by (#block=<id> or /a/<page>#block=<id> of the newer decision); nobody is notified." +
	" In an update, \"\" clears one and a change of text keeps them all; giving the block another type or tone drops them. In markdown the line after > [!DECISION] may be > (@name, 2026-12-31, decided, replaced by #block=b1), each part optional; a part that is neither stays as text and makes a decision without a status proposed, a name that fits nobody is left out and named in names_not_recorded, a link to a decision that is no longer on the page is dropped and counted in links_removed, and \\( at its start keeps one as text."

// DecisionsIn narrows the list of decisions.
type DecisionsIn struct {
	Query     string `json:"query,omitempty" jsonschema:"words in the decision, at most 200 characters; accents may be left out"`
	Status    string `json:"status,omitempty" jsonschema:"proposed, decided or replaced"`
	PageID    string `json:"page_id,omitempty" jsonschema:"only this page"`
	DecidedBy int64  `json:"decided_by,omitempty" jsonschema:"only decisions of this person, by the id in decided_by of a result"`
	Limit     int    `json:"limit,omitempty" jsonschema:"1 to 200, 200 when left out"`
}

// DecisionFields are the fields of a decision as doc_write takes them.
type DecisionFields struct {
	Status     *string `json:"status,omitempty" jsonschema:"decision: proposed, decided or replaced"`
	DecidedBy  *string `json:"decided_by,omitempty" jsonschema:"decision: e-mail of someone who can view the page"`
	Day        *string `json:"day,omitempty" jsonschema:"decision: YYYY-MM-DD"`
	ReplacedBy *string `json:"replaced_by,omitempty" jsonschema:"decision: #block=<id> on this page or /a/<page>#block=<id>"`
}

// WithDecisions turns on the decisions tool.
func WithDecisions(x *doc.DecisionIndex) Option { return func(h *handler) { h.decisions = x } }

func (h *handler) decisionList(ctx context.Context, req *mcp.CallToolRequest, in DecisionsIn) (*mcp.CallToolResult, doc.DecisionsJSON, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, doc.DecisionsJSON{}, toolErr("decisions", err)
	}
	out, err := h.decisions.Listed(ctx, doc.DecisionQuery{Viewer: u.ID, Words: in.Query, Status: in.Status, Page: in.PageID, Who: in.DecidedBy, Limit: in.Limit}, h.appOrigin)
	if err != nil {
		return nil, doc.DecisionsJSON{}, toolErr("decisions", err)
	}
	return nil, out, nil
}

func (e *docEdit) decide(b *doc.Block, f DecisionFields) error {
	if !b.IsDecision() {
		if derefOr(f.Status, "")+derefOr(f.DecidedBy, "")+derefOr(f.Day, "")+derefOr(f.ReplacedBy, "") != "" {
			return errors.New("chỉ khối quote có tone decision nhận status, decided_by, day và replaced_by")
		}
		return nil
	}
	if f.DecidedBy != nil {
		b.Who = 0
		if *f.DecidedBy != "" {
			if b.Who = e.people.Find(*f.DecidedBy); b.Who == 0 {
				return fmt.Errorf("%s không xem được trang nên không ghi là người quyết định được", *f.DecidedBy)
			}
		}
	}
	if f.ReplacedBy != nil {
		b.Newer = ""
		if *f.ReplacedBy != "" {
			var ok bool
			if b.Newer, ok = doc.ParseNewer(*f.ReplacedBy); !ok {
				return errors.New("replaced_by phải là #block=<id> hoặc /a/<trang>#block=<id>")
			}
			b.Newer = doc.Shorten(e.page, b.Newer)
		}
	}
	b.Due, b.Status = derefOr(f.Day, b.Due), derefOr(f.Status, b.Status)
	return nil
}

// DecisionNotes tells what a write left out of the decisions in its Markdown.
type DecisionNotes struct {
	LinksRemoved     int      `json:"links_removed,omitempty" jsonschema:"replaced_by links in the Markdown that were dropped because they point to no decision of this page any more"`
	NamesNotRecorded []string `json:"names_not_recorded,omitempty" jsonschema:"names after > [!DECISION], or at the end of a check line of a new page, that fit nobody who can view the page; they were left out"`
}

func notesOut(n doc.Notes) DecisionNotes { return DecisionNotes{n.Links, n.Names} }

func (o PublishOut) noting(p pages.Page, files []pages.File) PublishOut {
	i := slices.IndexFunc(files, func(f pages.File) bool { return f.Path == doc.Kind.SeedFile })
	if p.LiveKind == doc.Kind.Name && i >= 0 {
		o.DecisionNotes = notesOut(doc.SeedNotes(files[i].Data))
	}
	return o
}

func sameWords(a, b doc.Block) bool {
	return doc.PlainText(doc.BaseRuns(a.Runs)) == doc.PlainText(doc.BaseRuns(b.Runs))
}

func sameFacts(a, b doc.Block) bool {
	return a.Who == b.Who && a.Due == b.Due && a.Status == b.Status && a.Newer == b.Newer
}

// keepDecisions gives a decision of a rewritten text the block of the old decision with the same words, so links to it stay.
func (e *docEdit) keepDecisions(blocks, old []doc.Block, used map[string]bool) {
	for _, exact := range []bool{true, false} {
		for i := range blocks {
			b := &blocks[i]
			if b.ID != "" || !b.IsDecision() {
				continue
			}
			j := slices.IndexFunc(old, func(o doc.Block) bool {
				return o.IsDecision() && !used[o.ID] && sameWords(o, *b) && (!exact || sameFacts(o, *b))
			})
			if j >= 0 {
				b.ID, used[old[j].ID] = old[j].ID, true
			}
		}
	}
}

// settleLinks drops the links of blocks to a decision that is not on this page any more.
func (e *docEdit) settleLinks(blocks []doc.Block) {
	there := map[string]bool{}
	for _, b := range slices.Concat(e.blocks, blocks) {
		there["#"+b.ID] = b.IsDecision()
	}
	for i := range blocks {
		b := &blocks[i]
		b.Newer = doc.Shorten(e.page, b.Newer)
		if strings.HasPrefix(b.Newer, "#") && !there[b.Newer] {
			b.Newer = ""
			e.notes.Links++
		}
	}
}

func decisionOut(o *DocBlockOut, b doc.Block, people doc.People) {
	if !b.IsDecision() {
		return
	}
	o.Status, o.Day, o.DecidedBy, o.DecidedByLost = b.StatusNow(), b.Due, people.Ref(b.Who), b.Who != 0 && !people.Has(b.Who)
	if b.Newer != "" {
		o.ReplacedBy = doc.NewerAddress(b.Newer)
	}
}
