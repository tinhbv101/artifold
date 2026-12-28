package doc

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/ratelimit"
)

const (
	// MaxShared is how many different shared blocks one page shows; the rest say that the limit is reached.
	MaxShared = 20
	// MaxSharedBytes caps one shared section; it is above the size of one record, so a single block always fits.
	MaxSharedBytes = 512 << 10
	// MaxSharedReads is how many times one person may have shared blocks read in sharedReadsEvery, over all pages.
	MaxSharedReads   = 30
	sharedReadsEvery = 10 * time.Second
)

// States of a shared block. One the reader cannot see, in the trash or that never was has no entry at all, so the answer never tells them apart.
const (
	sharedOK      = "ok"
	sharedDeleted = "deleted"
	sharedLimit   = "limit"
)

// SharedPart is one block of a shared block. PollID is its id at the source, set only on a poll, whose votes are kept under it.
type SharedPart struct {
	Block
	PollID string `json:"id,omitempty"`
}

// SharedBlock is what one reader sees of a block, or of a heading with its section, of another document.
type SharedBlock struct {
	State  string       `json:"state"`
	Title  string       `json:"title,omitempty"`
	URL    string       `json:"url,omitempty"`
	Blocks []SharedPart `json:"blocks,omitempty"`
	Cut    bool         `json:"cut,omitempty"`
}

// SharedOut is what _live/computed returns for a document; Shared is keyed by "<source page>#<source block>".
type SharedOut struct {
	Origin string                 `json:"origin"`
	Max    int                    `json:"max"`
	Shared map[string]SharedBlock `json:"shared"`
}

// Shared resolves the shared blocks of a document with the reader's own access to each source.
type Shared struct {
	srv    *live.Server
	origin string
	watch  func(host string, uid int64, sources []string)
	reads  *ratelimit.Limiter
}

// NewShared wires resolving to srv; watch is told which sources a reader now sees on a page, to signal them when one changes.
func NewShared(srv *live.Server, origin string, watch func(host string, uid int64, sources []string)) *Shared {
	return &Shared{srv: srv, origin: origin, watch: watch, reads: ratelimit.New(MaxSharedReads, sharedReadsEvery, time.Now)}
}

func sharedKey(page, block string) string { return page + "#" + block }

// Compute is the live.ComputeFunc for documents. Public links, thumbnails and exports get no shared block: nobody knows who reads them.
func (s *Shared) Compute(ctx context.Context, pageID string, uid int64, public bool) (any, error) {
	out := SharedOut{Origin: s.origin, Max: MaxShared, Shared: map[string]SharedBlock{}}
	if public {
		return out, nil
	}
	v, err := s.srv.View(ctx, uid, pageID, Kind.Name)
	if err != nil {
		return nil, err
	}
	wanted, n := map[string][]string{}, 0
	for _, b := range Load(v.Records).Blocks() {
		if b.Block == "" || slices.Contains(wanted[b.Page], b.Block) {
			continue
		}
		if n++; n > MaxShared {
			out.Shared[sharedKey(b.Page, b.Block)] = SharedBlock{State: sharedLimit}
			continue
		}
		wanted[b.Page] = append(wanted[b.Page], b.Block)
	}
	if len(wanted) > 0 && !s.reads.Allow(strconv.FormatInt(uid, 10)) {
		return nil, live.ErrRate
	}
	seen := make([]string, 0, len(wanted))
	for page := range wanted {
		switch _, _, err := s.srv.Visible(ctx, uid, page, Kind.Name); {
		case err == nil:
			seen = append(seen, page)
		case !hidden(err):
			return nil, err
		}
	}
	s.watch(pageID, uid, seen)
	if len(seen) == 0 {
		return out, nil
	}
	release, err := sheet.AcquireRead(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	for _, page := range seen {
		src, err := s.srv.View(ctx, uid, page, Kind.Name)
		if hidden(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		all := Load(src.Records).Blocks()
		for _, id := range wanted[page] {
			got := section(page, all, id)
			got.Title, got.URL = src.Page.Title, s.origin+"/a/"+page+"#block="+url.PathEscape(id)
			out.Shared[sharedKey(page, id)] = got
		}
	}
	return out, nil
}

func hidden(err error) bool {
	return errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) || errors.Is(err, live.ErrNotLive)
}

// section is the block id, and for a heading everything up to the next heading of its level or above, as accepted text only.
func section(page string, all []Block, id string) SharedBlock {
	i := slices.IndexFunc(all, func(b Block) bool { return b.ID == id })
	if i < 0 {
		return SharedBlock{State: sharedDeleted}
	}
	end := i + 1
	if all[i].Type == "heading" {
		for end < len(all) && (all[end].Type != "heading" || all[end].Level > all[i].Level) {
			end++
		}
	}
	out, size := SharedBlock{State: sharedOK}, 0
	for _, b := range all[i:end] {
		if b.Type == "toc" {
			continue
		}
		b.At, b.Runs = "", BaseRuns(b.Runs)
		if strings.HasPrefix(b.Newer, "#") {
			b.Newer = page + b.Newer
		}
		data, err := Marshal(b)
		if size += len(data); err != nil || size > MaxSharedBytes {
			out.Cut = true
			break
		}
		part := SharedPart{Block: b}
		if b.Poll != nil {
			part.PollID = b.ID
		}
		out.Blocks = append(out.Blocks, part)
	}
	return out
}

// hideSource blanks where a shared block comes from; the empty block field still tells it from an ordinary embed.
func hideSource(r live.Record) live.Record {
	d := rawBlock(r.Data)
	if r.Coll != "blocks" || refOf(d).Block == "" {
		return r
	}
	d["page"], d["block"] = json.RawMessage(`""`), json.RawMessage(`""`)
	if data, err := json.Marshal(d); err == nil {
		r.Data = data
	}
	return r
}

type sharedRef struct{ Type, Page, Block string }

func refOf(d map[string]json.RawMessage) sharedRef {
	return sharedRef{str(d["type"]), str(d["page"]), str(d["block"])}
}

func rawBlock(data json.RawMessage) map[string]json.RawMessage {
	var d map[string]json.RawMessage
	_ = json.Unmarshal(data, &d)
	return d
}

// Binds lists the source pages of the shared blocks the batch adds or points elsewhere. It reads the page only when an op names a source, never while people type.
func Binds(read func(coll string) ([]live.Record, error), ops []live.Op) ([]string, error) {
	if !slices.ContainsFunc(ops, func(o live.Op) bool {
		return o.Coll == "blocks" && (rawBlock(o.Data)["block"] != nil || o.Fields["block"] != nil || o.Fields["page"] != nil)
	}) {
		return nil, nil
	}
	recs, err := read("blocks")
	if err != nil {
		return nil, err
	}
	now := map[string]map[string]json.RawMessage{}
	for _, r := range recs {
		if !r.Deleted {
			now[r.ID] = rawBlock(r.Data)
		}
	}
	var out []string
	for _, o := range ops {
		if o.Coll != "blocks" {
			continue
		}
		id := o.Names()
		next := rawBlock(o.Data)
		if o.Op == "patch" {
			next = maps.Clone(now[id])
			if next == nil {
				next = map[string]json.RawMessage{}
			}
			maps.Copy(next, o.Fields)
		}
		ref := refOf(next)
		if ref.Block != "" && ref != refOf(now[id]) && !slices.Contains(out, ref.Page) {
			out = append(out, ref.Page)
		}
		now[id] = next
	}
	return out, nil
}
