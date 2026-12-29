package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"teampages/internal/pages"
)

type unlockedKey struct{}

// WithUnlocked makes the writes of ctx need pageID unlocked too, as an answer written into a sheet needs its form.
func WithUnlocked(ctx context.Context, pageID string) context.Context {
	return context.WithValue(ctx, unlockedKey{}, pageID)
}

func errLocked() *RefusedError {
	return &RefusedError{Reason: pages.ErrLocked.Error(), Locked: true}
}

func lockedFor(ctx context.Context, tx *sql.Tx, pageID string, by Author) (bool, error) {
	if by.Upkeep {
		return false, nil
	}
	if other, ok := ctx.Value(unlockedKey{}).(string); ok {
		if err := pages.CheckUnlocked(ctx, tx, other); errors.Is(err, pages.ErrLocked) {
			return false, errLocked()
		} else if err != nil {
			return false, err
		}
	}
	err := pages.CheckUnlocked(ctx, tx, pageID)
	if errors.Is(err, pages.ErrLocked) {
		return true, nil
	}
	return false, err
}

func (k Kind) allowedLocked(by Author, o Op) bool {
	return o.Coll == "comments" && !o.moves() && o.Settles == "" && (!by.ViewOnly || k.ViewerWrites)
}

func lockedComment(old, data json.RawMessage) error {
	was, _ := parseObject(old)
	is, _ := parseObject(data)
	for _, m := range []map[string]json.RawMessage{was, is} {
		for f := range m {
			emptied := f == "text" && string(is["gone"]) == "1" && text(is[f]) == ""
			if !slices.Contains([]string{"resolved", "gone", "re"}, f) && !emptied && !sameJSON(was[f], is[f]) {
				return errors.New("trang đã chốt nên không sửa được bình luận đã gửi")
			}
		}
	}
	return nil
}

// Naming returns the records of coll, on every page of kind, whose data holds id.
func (s *Server) Naming(ctx context.Context, kind, coll, id string) ([]json.RawMessage, error) {
	return s.store.naming(ctx, kind, coll, id)
}

// Maintain is EditAsSystem for upkeep that does not change what a page says, such as compaction; a locked page takes it too.
func (s *Server) Maintain(ctx context.Context, pageID, kind string, maxOps int, fn EditFunc) (int64, error) {
	k, ok := s.kinds[kind]
	if !ok {
		return 0, ErrNotLive
	}
	return s.edit(ctx, pageID, k, Author{Upkeep: true}, maxOps, fn)
}
