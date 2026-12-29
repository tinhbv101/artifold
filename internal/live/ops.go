package live

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"teampages/internal/pages"
)

// Limits from the spec; MaxRecords and MaxPageBytes are the board's, other kinds set their own.
const (
	MaxRecords     = 2000
	MaxRecordBytes = 200 << 10
	MaxPageBytes   = 4 << 20
	MaxOps         = 100
)

// Limits caps one page's live records, their total bytes and one record's bytes (0: MaxRecordBytes).
type Limits struct{ MaxRecords, MaxBytes, MaxRecordBytes int }

var (
	ErrLimit    = errors.New("vượt giới hạn")
	ErrConflict = errors.New("dữ liệu đã bị thay đổi")
	// ErrStale means the requested changes were purged; the caller must take a full snapshot.
	ErrStale = errors.New("dữ liệu quá cũ")

	idRe   = regexp.MustCompile(`^[A-Za-z0-9_.~:@+-]{1,40}$`)
	collRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,19}$`)
)

type Author struct {
	ID    int64
	Name  string
	Guest bool
	// ViewOnly marks a view-role member writing to a kind with ViewerWrites; the kind's Stamp limits what it may change.
	ViewOnly bool
	// Scripted marks a browser write from a page that runs its author's own script, which may act without the member knowing.
	Scripted bool
	// Restore marks a history restore, whose records carry stamps the server made earlier.
	Restore bool
	// Upkeep marks maintenance that does not change what the page says; the lock of a page does not stop it.
	Upkeep bool
	// Source is set by WithSource on the write's context, such as SourceAutomation.
	Source string
}

// System reports whether the writer is the server itself (restores, compaction), which bypasses authorship rules.
// A guest has ID 0 too but is never the system.
func (a Author) System() bool { return a.ID == 0 && !a.Guest }

type Op struct {
	Op     string                     `json:"op"`
	Coll   string                     `json:"coll"`
	ID     string                     `json:"id"`
	Data   json.RawMessage            `json:"data,omitempty"`
	Fields map[string]json.RawMessage `json:"fields,omitempty"`
	IfSeq  *int64                     `json:"if_seq,omitempty"`
	// Base is the value of each merged field the edit started from; the store merges the edit into the current value.
	// It is client input: it decides how texts are combined, never what the author may change.
	Base map[string]json.RawMessage `json:"base,omitempty"`
	// OpID names the op among its author's own, so a resend is answered without applying it twice.
	OpID string `json:"op_id,omitempty"`
	// Seen is the page seq the author's edit was made on, so an op on text that was split or joined since reaches that text.
	Seen *int64 `json:"seen,omitempty"`
	// To is the other record of a split (which gets the text from Offset, in code points of Base, on, and Data for the rest) or of a
	// join (which gets the text of ID, after a space when Apart is 1 and two words would touch).
	To     string `json:"to,omitempty"`
	Offset int    `json:"offset,omitempty"`
	Apart  int    `json:"apart,omitempty"`
	// Settles names the suggestion a patch accepts or rejects; the patch is skipped when it is no longer pending.
	Settles string `json:"settles,omitempty"`
	// Moved marks an op of an expansion that carries stored text over unchanged, so Stamp leaves its authors alone. Never from a client.
	Moved bool `json:"-"`
}

func (o Op) moves() bool { return o.Op == "split" || o.Op == "join" }

// Names is the id an answer calls the op by: the record a split makes, else the one the op is on.
func (o Op) Names() string {
	if o.Op == "split" {
		return o.To
	}
	return o.ID
}

type Record struct {
	Coll    string          `json:"coll"`
	ID      string          `json:"id"`
	Data    json.RawMessage `json:"data,omitempty"`
	Seq     int64           `json:"seq"`
	Deleted bool            `json:"deleted,omitempty"`
	Updated int64           `json:"-"` // unix seconds of the last write, for maintenance
}

// Validator checks the merged object of a set or patch; its error text is shown to users.
// It runs inside Apply's transaction on a single-connection pool, so it must not touch the database.
type Validator func(coll, id string, data map[string]json.RawMessage) error

// Kind is one type of live page; register it on the Server before serving.
type Kind struct {
	Name     string // pages.live_kind
	Marker   string // runtime path whose reference in the root index.html makes a page this kind
	SeedFile string // root file that seeds a never-written store
	Label    string // badge text in the app
	// Colls are the only collections a page of this kind stores and serves. nil: any.
	Colls    []string
	Validate Validator
	Limits
	// Merge combines an op's base, its new value (nil: the record is being deleted) and the stored value of one field;
	// "[]" means nothing is left; a null base puts back text that was deleted. It checks base itself and takes its work from budget.
	// nil: the kind takes no ops with a base.
	Merge func(field string, base, ours, cur json.RawMessage, budget *int) (json.RawMessage, error)
	// Expand turns a split, a join, a settling patch or an op on text that moved since its author saw it into the plain sets, patches
	// and deletes that carry it out together. nil result: nothing is left to act on. nil: the kind takes no splits, joins or settles.
	Expand    func(v Reader, o Op) (*Expansion, error)
	ParseSeed func([]byte) ([]Op, error) // nil: the kind never seeds; gets nil when the seed file is missing
	Check     Checker                    // nil: no page-level rules
	// Reclaim returns ops that free records without changing what users see, given the snapshot and the
	// batch that hit MaxRecords (nil when the batch is recomputed after); browser and edit writes apply them
	// once, then retry. nil: the batch is refused.
	Reclaim func(recs []Record, batch []Op) []Op
	// Stamp runs after the merge and before Validate (old nil on create, or on a delete of a record that does not
	// parse; merged nil on delete) and returns the object to store; its error refuses the op with its text.
	// System edits pass Author{ID: 0}. nil: no-op.
	Stamp    func(a Author, op Op, old, merged map[string]json.RawMessage, now time.Time) (map[string]json.RawMessage, error)
	Private  []string // collections withheld from public-link viewers
	Withheld func(Record) bool
	// Reveals reports a change after which Shown lets through stored records it hid before, as when a deleted tab returns. nil: none does.
	Reveals func(w Written) bool
	// Beside names the collections public viewers get again with a change, as when a new row brings back an object whose range was empty.
	Beside func(w Written) []string
	// Shown returns recs, in order, as public viewers and templates may get them: a Tombstone for what a deleted owner leaves behind, and
	// records without such fields. read returns a collection's records as stored now; it must not change recs. nil: nothing is left behind.
	Shown      func(read func(coll string) ([]Record, error), recs []Record) ([]Record, error)
	SoftDelete []string
	// Text returns the page's searchable plain text from a snapshot. nil: the page is indexed by title only.
	Text func(recs []Record) string
	// Import reads an uploaded file once; the returned func turns a snapshot into one batch and tells what it added.
	// nil: the kind takes no uploads.
	Import func(file []byte) (func(recs []Record, newID func() string) ([]Op, Imported, error), error)
	// Binds lists the pages a member's batch newly points records at, given the committed records; the writer must be
	// able to view each, the page owner included. Restores and template copies skip it. nil: no check.
	Binds func(read func(coll string) ([]Record, error), ops []Op) ([]string, error)
	// Settle rewrites a member's batch before it is checked and stored; read returns a collection of the page and page all records of another
	// one, as committed, or none when a may not view it. nil: stored as sent.
	Settle func(a Author, read, page func(name string) ([]Record, error), ops []Op) ([]Op, error)
	// Guard checks a member's batch before the store transaction, so canView may read the database; system edits and
	// restores skip it. nil: no check.
	Guard func(ops []Op, canView func(uid int64) (bool, error)) error
	// Index keeps tables made from the records of a page in step: it runs in the store transaction of every write, drafts aside, after
	// the records are checked and before they are stored, and returns the people the batch newly names. It may use only tx. nil: none.
	Index func(ctx context.Context, tx *sql.Tx, b IndexBatch) ([]Assigned, error)
	// Assignees lists the people a member's batch names who were not named there before; each must be able to view the page, else
	// NoAssignee refuses the batch. It runs before the store transaction. Restores and system edits skip it. nil: no check.
	Assignees  func(ctx context.Context, db *sql.DB, pageID string, ops []Op) ([]Assigned, error)
	NoAssignee error
	// OwnerOnly refuses ops that only the page owner may make; members' batches are checked like Guard. nil: no check.
	OwnerOnly func(ops []Op) error
	// Protected refuses a member's ops on records only some members may change; read returns a collection's
	// committed records. The page owner passes. nil: no check.
	Protected func(uid int64, read func(coll string) ([]Record, error), ops []Op) error
	// ViewerWrites lets view-role members send ops, stamped with Author.ViewOnly so Stamp can refuse all but what they may do.
	ViewerWrites bool
	// Targets lists the pages a member's batch points at; each must be a page of this kind the writer can view. nil: no check.
	Targets func(ops []Op) []string
	// RefColls are the collections a member's frame may read from another page of this kind it can view (_live/refs).
	RefColls []string
	// PublicRecord returns the copy of a live record that public-link viewers get; it must not change r. nil: as stored.
	PublicRecord func(r Record) Record
	// PublicStream changes what is left of a record once more for the streams of public viewers and thumbnails only;
	// templates, which copy PublicRecord, keep what it takes out. nil: no change.
	PublicStream func(r Record) Record
	// Copy says what a copy of a page of this kind takes along. nil: pages of the kind cannot be copied.
	Copy *CopyRules
	// Draft lets editors keep a private draft of one collection and publish it as one batch. nil: no drafts.
	Draft *DraftRules
	// Restored drops or changes the ops of a restore that would touch what the page's own tables hold on to, and names what stayed. nil: none.
	Restored func(ctx context.Context, d *sql.DB, pageID string, cur []Record, ops []Op) ([]Op, []string, error)
}

// IndexBatch is one write as Kind.Index sees it; Ops are those that were carried out, in order, and Changed holds the records as the batch
// leaves them.
type IndexBatch struct {
	PageID  string
	By      Author
	Now     time.Time
	Ops     []Op
	Changed []Record
}

// Assigned is a person newly named on a block.
type Assigned struct {
	Block string
	Who   int64
}

// public drops records of the kind's private collections.
func (k Kind) public(recs []Record) []Record {
	if len(k.Private) == 0 {
		return recs
	}
	out := []Record{}
	for _, r := range recs {
		if !slices.Contains(k.Private, r.Coll) {
			out = append(out, r)
		}
	}
	return out
}

// Checker enforces page-level rules on a merged batch; read returns a collection's live records as the batch leaves them.
// It runs inside Apply's transaction; a plain error refuses the batch with its text, ErrLimit and RefusedError pass as is.
type Checker func(read func(coll string) ([]Record, error), ops []Op) error

// ValidID reports whether s follows the store's id rule.
func ValidID(s string) bool { return idRe.MatchString(s) && strings.Trim(s, ".") != "" }

// Markers maps kind name to runtime marker, for pages.LiveKind.
func Markers(kinds []Kind) map[string]string {
	m := make(map[string]string, len(kinds))
	for _, k := range kinds {
		m[k.Name] = k.Marker
	}
	return m
}

// Seeds maps runtime marker to seed file, for content.WithSeeds.
func Seeds(kinds []Kind) map[string]string {
	m := make(map[string]string, len(kinds))
	for _, k := range kinds {
		m[k.Marker] = k.SeedFile
	}
	return m
}

// Labels maps kind name to its badge text.
func Labels(kinds []Kind) map[string]string {
	m := make(map[string]string, len(kinds))
	for _, k := range kinds {
		m[k.Name] = k.Label
	}
	return m
}

// Result of Apply; Skipped lists ids of patch/delete ops dropped because the record was missing or deleted.
type Result struct {
	Seq     int64    `json:"seq"`
	Applied []Record `json:"applied"`
	Skipped []string `json:"skipped"`
	Created []Record `json:"-"`
	// Repeated maps the author's op ids that an earlier batch applied to that batch's seq; OpIDs are those of this batch.
	Repeated map[string]int64 `json:"repeated,omitempty"`
	OpIDs    []string         `json:"-"`
	// SkippedOps names the skipped ops that carry an op id.
	SkippedOps []string `json:"skipped_ops,omitempty"`
	// Unfollowed names the ops applied to their own record though its text was split or joined since, further than it is followed.
	Unfollowed []string `json:"unfollowed,omitempty"`
	Moves      []Move   `json:"-"`
	// reveals: Kind.Reveals reported a change of the batch.
	reveals bool
	// beside are the collections Kind.Beside named.
	beside []string
	// Assigned are the people the batch newly names, as Kind.Index found them.
	Assigned []Assigned `json:"-"`
}

// RefusedError is a write the page does not take. With Locked it matches pages.ErrLocked: the page takes it once unlocked.
type RefusedError struct {
	IDs    []string
	Reason string
	Locked bool
}

func (e *RefusedError) Error() string        { return e.Reason }
func (e *RefusedError) Is(target error) bool { return e.Locked && target == pages.ErrLocked }

// ConflictError names the record whose if_seq was stale; it matches ErrConflict.
type ConflictError struct{ ID string }

func (e *ConflictError) Error() string        { return ErrConflict.Error() + ": " + e.ID }
func (e *ConflictError) Is(target error) bool { return target == ErrConflict }

func refuse(id, reason string) *RefusedError {
	return &RefusedError{IDs: []string{id}, Reason: reason}
}

func checkOpShape(o Op) error {
	if !collRe.MatchString(o.Coll) {
		return refuse(o.ID, "tên nhóm không hợp lệ")
	}
	if !ValidID(o.ID) {
		return refuse(o.ID, "mã phần tử không hợp lệ")
	}
	if o.OpID != "" && !ValidID(o.OpID) || o.OpID == "" && o.Base != nil && !o.moves() || o.Seen != nil && *o.Seen < 0 {
		return refuse(o.Names(), "mã thao tác không hợp lệ")
	}
	if o.moves() {
		if !ValidID(o.To) || o.To == o.ID || o.Offset < 0 || o.Settles != "" {
			return refuse(o.Names(), "thao tác không hợp lệ")
		}
		return nil
	}
	for f, base := range o.Base {
		if _, ok := o.Fields[f]; !ok && o.Op == "patch" || o.Op == "set" && !isNull(base) {
			return refuse(o.ID, "bản gốc phải đi cùng trường được sửa")
		}
	}
	if o.Settles != "" && (o.Op != "patch" || !ValidID(o.Settles)) {
		return refuse(o.ID, "thao tác không hợp lệ")
	}
	switch o.Op {
	case "patch":
		if len(o.Fields) == 0 {
			return refuse(o.ID, "thiếu trường cần sửa")
		}
		return nil
	case "set", "delete":
		return nil
	}
	return refuse(o.ID, "thao tác không hợp lệ")
}

// parseObject accepts only a JSON object.
func parseObject(raw json.RawMessage) (map[string]json.RawMessage, bool) {
	var m map[string]json.RawMessage
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' || json.Unmarshal(t, &m) != nil {
		return nil, false
	}
	return m, true
}

func isNull(v json.RawMessage) bool { return string(bytes.TrimSpace(v)) == "null" }

// recordCapError is the page's record cap, so a kind with Reclaim can free records and retry.
type recordCapError struct{ error }

func (e recordCapError) Unwrap() error { return e.error }

func limitErr(format string, a ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrLimit}, a...)...)
}

// PublicText is the searchable text a public viewer may see: no private collections, no withheld records.
func (k Kind) PublicText(recs []Record) string {
	if k.Text == nil {
		return ""
	}
	return k.Text(k.publicView(recs))
}
