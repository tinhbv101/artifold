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

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// CopyRules says what a copy of a page of a kind holds. Every collection of the kind is in Takes or in Leaves; one in
// neither stays behind too.
type CopyRules struct {
	// Takes lists the collections that are copied with the only fields copied of their records; nil: every field.
	Takes map[string][]string
	// Leaves lists the collections left behind on purpose.
	Leaves []string
	// Clean drops from the records of Takes what must stay behind. It returns new records and leaves its input alone. nil: nothing to drop.
	Clean func(c Copying, recs []Record) ([]Record, error)
}

// Copying is one copy being made: By makes it, KeepMine keeps what is given to them.
type Copying struct {
	By       int64
	KeepMine bool
	Now      time.Time
}

// Keeps tells whether the copy keeps uid on what is given to them.
func (c Copying) Keeps(uid int64) bool { return c.KeepMine && uid == c.By }

// OnCopied registers fn to run in the transaction in which the user by makes the copy pageID of the page from, after its records are stored.
func (s *Server) OnCopied(fn func(ctx context.Context, tx *sql.Tx, from string, by int64, pageID, kind string, recs []Record) error) {
	s.onCopied = fn
}

// CopyPage reads the live page src as u may take it along; see pages.LiveCopier.
func (s *Server) CopyPage(ctx context.Context, u auth.User, src pages.Page, id string, keepMine bool) (string, func(context.Context, *sql.Tx) error, error) {
	k, ok := s.kinds[src.LiveKind]
	if !ok || k.Copy == nil {
		return "", nil, &NotLiveError{Kind: src.LiveKind}
	}
	v, err := s.PeekPage(ctx, src)
	if err != nil {
		return "", nil, err
	}
	recs, err := k.copied(Copying{By: u.ID, KeepMine: keepMine, Now: s.now()}, v.Records)
	if err != nil {
		return "", nil, err
	}
	ops := make([]Op, len(recs))
	for i, r := range recs {
		if recs[i].Data, err = pointAt(r.Data, src.ID, id); err != nil {
			return "", nil, err
		}
		ops[i] = Op{Op: "set", Coll: r.Coll, ID: r.ID, Data: recs[i].Data}
	}
	a, err := s.author(ctx, u.ID)
	if err != nil {
		return "", nil, err
	}
	return k.SeedFile, func(ctx context.Context, tx *sql.Tx) error {
		if len(ops) == 0 {
			_, err := tx.ExecContext(ctx, `UPDATE live_stores SET seq = 1 WHERE page_id = ?`, id)
			return err
		}
		_, _, err := s.store.applyIn(ctx, tx, id, a, ops, k, k.Name)
		var refused *RefusedError
		if errors.As(err, &refused) || errors.Is(err, ErrLimit) {
			return fmt.Errorf("%w: %s", pages.ErrInvalid, err)
		}
		if err != nil || s.onCopied == nil {
			return err
		}
		return s.onCopied(ctx, tx, src.ID, u.ID, id, k.Name, recs)
	}, nil
}

func (k Kind) copied(c Copying, recs []Record) ([]Record, error) {
	var out []Record
	for _, r := range recs {
		fields, ok := k.Copy.Takes[r.Coll]
		if !ok || r.Deleted {
			continue
		}
		r = Record{Coll: r.Coll, ID: r.ID, Data: r.Data}
		if fields != nil {
			d, _ := parseObject(r.Data)
			for f := range d {
				if !slices.Contains(fields, f) {
					delete(d, f)
				}
			}
			var err error
			if r.Data, err = marshal(d); err != nil {
				return nil, err
			}
		}
		out = append(out, r)
	}
	if k.Copy.Clean == nil {
		return out, nil
	}
	return k.Copy.Clean(c, out)
}

// EditRecords returns recs with edit applied to the parsed fields of each; edit returns false to drop a record.
func EditRecords(recs []Record, edit func(r Record, d map[string]json.RawMessage) (bool, error)) ([]Record, error) {
	out := make([]Record, 0, len(recs))
	for _, r := range recs {
		d, ok := parseObject(r.Data)
		if !ok {
			continue
		}
		keep, err := edit(r, d)
		if err != nil {
			return nil, err
		}
		if !keep {
			continue
		}
		if r.Data, err = marshal(d); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}

// Without returns recs after ops, which are plain deletes and patches that only set or remove fields.
func Without(recs []Record, ops []Op) ([]Record, error) {
	type key struct{ coll, id string }
	gone, patch := map[key]bool{}, map[key]map[string]json.RawMessage{}
	for _, o := range ops {
		if o.Op == "delete" {
			gone[key{o.Coll, o.ID}] = true
		} else {
			patch[key{o.Coll, o.ID}] = o.Fields
		}
	}
	return EditRecords(recs, func(r Record, d map[string]json.RawMessage) (bool, error) {
		for f, v := range patch[key{r.Coll, r.ID}] {
			if isNull(v) {
				delete(d, f)
			} else {
				d[f] = v
			}
		}
		return !gone[key{r.Coll, r.ID}], nil
	})
}

var pageLinkRe = regexp.MustCompile(`^(https?://[^/\s]+/a/)([0-9a-f-]{36})(#\S*)?$`)

// pointAt makes the references of a record to the page from, as an id or as a link to the page itself, name the page to.
// A link to something under the page, such as an attachment, is not copied and keeps pointing where it did.
func pointAt(data json.RawMessage, from, to string) (json.RawMessage, error) {
	if !bytes.Contains(data, []byte(from)) {
		return data, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch v := v.(type) {
		case string:
			if v == from {
				return to
			}
			if block, ok := strings.CutPrefix(v, from+"#"); ok && !strings.ContainsAny(block, " \n\t") {
				return to + "#" + block
			}
			if m := pageLinkRe.FindStringSubmatch(v); m != nil && m[2] == from {
				return m[1] + to + m[3]
			}
		case []any:
			for i := range v {
				v[i] = walk(v[i])
			}
		case map[string]any:
			for k := range v {
				v[k] = walk(v[k])
			}
		}
		return v
	}
	return marshal(walk(v))
}
