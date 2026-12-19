package live

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/pages"
)

const (
	CurrentSide    = "current"
	summaryRunes   = 80
	diffPerSecond  = previewPerSecond
	statusAdded    = "added"
	statusRemoved  = "removed"
	statusModified = "changed"
)

var summaryKeys = []string{"title", "text", "name", "label", "type"}

// RecordChange is one record added, removed (deleted or marked gone) or changed between two states of a live page.
type RecordChange struct {
	Coll    string   `json:"coll"`
	ID      string   `json:"id"`
	Status  string   `json:"status"`
	Summary string   `json:"summary,omitempty"`
	Fields  []string `json:"fields,omitempty"`
}

// DiffSides returns a live page's kind and the public records of two states, each a snapshot id or "current";
// userID must be able to view the page.
func (s *Server) DiffSides(ctx context.Context, userID int64, pageID, from, to string) (string, []Record, []Record, error) {
	_, k, err := s.historyPage(ctx, userID, pageID)
	if err != nil {
		return "", nil, nil, err
	}
	if !validSide(from) || !validSide(to) {
		return "", nil, nil, fmt.Errorf("%w: from and to must be a snapshot id or %q", pages.ErrInvalid, CurrentSide)
	}
	if !s.allow(rateKey{userID, "\x00diff", false}, diffPerSecond) {
		return "", nil, nil, ErrRate
	}
	before, err := s.side(ctx, pageID, k, from)
	if err != nil {
		return "", nil, nil, err
	}
	after, err := s.side(ctx, pageID, k, to)
	if err != nil {
		return "", nil, nil, err
	}
	return k.Name, before, after, nil
}

func validSide(v string) bool {
	if v == CurrentSide {
		return true
	}
	n, err := strconv.ParseInt(v, 10, 64)
	return err == nil && n > 0
}

func (s *Server) side(ctx context.Context, pageID string, k Kind, v string) ([]Record, error) {
	var recs []Record
	var err error
	if v == CurrentSide {
		_, recs, err = s.store.Snapshot(ctx, pageID)
	} else {
		id, _ := strconv.ParseInt(v, 10, 64)
		_, recs, err = s.loadSnapshot(ctx, pageID, k, id)
	}
	if err != nil {
		return nil, err
	}
	return k.public(recs), nil
}

type recFields map[string]any

func decodeFields(r Record) (recFields, bool) {
	if r.Deleted {
		return nil, false
	}
	var f recFields
	if json.Unmarshal(r.Data, &f) != nil {
		f = recFields{}
	}
	return f, f["gone"] != float64(1)
}

// DiffRecords lists records that differ between before and after, ordered by collection and id.
func DiffRecords(before, after []Record) []RecordChange {
	old, cur := map[key]recFields{}, map[key]recFields{}
	for _, r := range before {
		if f, ok := decodeFields(r); ok {
			old[key{r.Coll, r.ID}] = f
		}
	}
	for _, r := range after {
		if f, ok := decodeFields(r); ok {
			cur[key{r.Coll, r.ID}] = f
		}
	}
	var out []RecordChange
	for k, a := range old {
		b, ok := cur[k]
		if !ok {
			out = append(out, RecordChange{Coll: k.coll, ID: k.id, Status: statusRemoved, Summary: summary(a)})
		} else if changed := changedFields(a, b); len(changed) > 0 {
			out = append(out, RecordChange{Coll: k.coll, ID: k.id, Status: statusModified, Summary: summary(b), Fields: changed})
		}
	}
	for k, b := range cur {
		if _, ok := old[k]; !ok {
			out = append(out, RecordChange{Coll: k.coll, ID: k.id, Status: statusAdded, Summary: summary(b)})
		}
	}
	slices.SortFunc(out, func(a, b RecordChange) int {
		return cmp.Or(strings.Compare(a.Coll, b.Coll), strings.Compare(a.ID, b.ID))
	})
	return out
}

func changedFields(a, b recFields) []string {
	names := slices.Collect(maps.Keys(a))
	for k := range b {
		if _, ok := a[k]; !ok {
			names = append(names, k)
		}
	}
	slices.Sort(names)
	return slices.DeleteFunc(names, func(f string) bool { return reflect.DeepEqual(a[f], b[f]) })
}

func summary(f recFields) string {
	for _, k := range summaryKeys {
		if s, ok := f[k].(string); ok && strings.TrimSpace(s) != "" {
			return clip(s, summaryRunes)
		}
	}
	return ""
}

// clip collapses whitespace and cuts s to at most n runes, marking a cut with an ellipsis.
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}
