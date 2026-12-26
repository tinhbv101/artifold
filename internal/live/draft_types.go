package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// DraftRules lets a kind keep private drafts of one collection and merge them back.
type DraftRules struct {
	Coll string
	// Clean turns a live record into its draft copy, such as settling pending suggestions.
	Clean func(r Record) Record
	// Check refuses a draft record the kind does not allow in drafts.
	Check func(data map[string]json.RawMessage) error
	// Merge computes the batch that brings the draft into the live records: base is the draft's start,
	// ours the draft, theirs the live records now; picks resolve conflicts by record id.
	Merge func(base, ours, theirs []Record, picks map[string]DraftPick) (DraftMerge, error)
	// Held takes out of a merge, as conflicts or by a pick, what the page's own tables do not allow. nil: nothing.
	Held func(ctx context.Context, d *sql.DB, pageID string, now time.Time, theirs []Record, m DraftMerge, picks map[string]DraftPick) (DraftMerge, error)
}

// DraftPick resolves one conflict: Pick is "ours" (the draft) or "theirs" (the live record), or Text replaces the record's text.
type DraftPick struct {
	Pick string  `json:"pick,omitempty"`
	Text *string `json:"text,omitempty"`
}

// DraftConflict is a record changed on both sides; Kind is edit, deleted_in_draft, deleted_in_doc, or votes for a poll that people have voted in.
type DraftConflict struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Type   string `json:"type,omitempty"`
	Base   string `json:"base"`
	Ours   string `json:"ours"`
	Theirs string `json:"theirs"`
	// OursStyle and TheirsStyle hold the fields besides the text that differ between the two sides; "" is none.
	OursStyle   map[string]string `json:"ours_style,omitempty"`
	TheirsStyle map[string]string `json:"theirs_style,omitempty"`
}

// DraftMerge is a merge's batch, its unresolved conflicts and the records whose pending suggestions it drops.
type DraftMerge struct {
	Ops       []Op
	Conflicts []DraftConflict
	Dropped   []string
}
