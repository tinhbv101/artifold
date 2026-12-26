package agenda

import (
	"context"
	"encoding/json"
	"errors"
	"slices"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

// Undo says how to take a tick back: Column and At are the place a card had, DoneColumn and DoneAt the one the tick gave it.
// It is empty when nothing was changed.
type Undo struct {
	Kind, Page, ID, Title string
	Column, At            string
	DoneColumn, DoneAt    string
}

var (
	errNoTick   = i18n.Wrap(pages.ErrInvalid, "loại này không đánh dấu xong tại đây")
	errNotYours = i18n.Wrap(pages.ErrInvalid, "việc này không còn được giao cho bạn, hãy tải lại trang")
)

// Tick marks a card or a document task done as u, through the same path as an edit in the page. A card goes to the board's
// first done column.
func (s *Service) Tick(ctx context.Context, u auth.User, kind, page, id string) (Undo, error) {
	undo := Undo{Kind: kind, Page: page, ID: id}
	var changed bool
	edit := func(_ int64, recs []live.Record) ([]live.Op, error) {
		if kind == KindTask {
			b, err := checkBlock(recs, id)
			if err == nil && b.Who != u.ID {
				err = errNotYours
			}
			changed, undo.Title = err == nil && b.Checked != 1, doc.PlainText(doc.BaseRuns(b.Runs))
			if !changed {
				return nil, err
			}
			return checkOps(id, `1`), nil
		}
		board := tasks.Load(recs)
		card, ok := board.Card(id)
		if !ok {
			return nil, pages.ErrNotFound
		}
		if !slices.Contains(card.Assignees, u.ID) {
			return nil, errNotYours
		}
		ops, column, at, err := tasks.DoneOps(board, id)
		changed, undo.Title, undo.Column, undo.At, undo.DoneColumn, undo.DoneAt = len(ops) > 0, card.Title, card.Column, card.At, column, at
		return ops, err
	}
	err := s.write(ctx, u, kind, page, edit)
	if errors.Is(err, tasks.ErrNoDoneColumn) {
		err = i18n.Wrap(pages.ErrInvalid, "bảng việc này chưa có cột hoàn thành")
	}
	if err != nil || !changed {
		return Undo{}, err
	}
	return undo, nil
}

// Untick takes a tick back; a card that was moved since, or a task that is open again, stays as it is and changed is false.
func (s *Service) Untick(ctx context.Context, u auth.User, was Undo) (changed bool, err error) {
	reopen := func(recs []live.Record) ([]live.Op, error) {
		if was.Kind == KindTask {
			b, err := checkBlock(recs, was.ID)
			if err != nil || b.Checked != 1 {
				return nil, err
			}
			return checkOps(was.ID, `null`), nil
		}
		board := tasks.Load(recs)
		card, ok := board.Card(was.ID)
		if !ok {
			return nil, pages.ErrNotFound
		}
		if card.Column != was.DoneColumn || card.At != was.DoneAt {
			return nil, nil
		}
		return tasks.ReopenOps(board, was.ID, was.Column, was.At)
	}
	err = s.write(ctx, u, was.Kind, was.Page, func(_ int64, recs []live.Record) ([]live.Op, error) {
		ops, err := reopen(recs)
		changed = len(ops) > 0
		return ops, err
	})
	if errors.Is(err, tasks.ErrNoPlace) {
		err = i18n.Wrap(pages.ErrInvalid, "không đưa thẻ về chỗ cũ được, hãy chuyển thẻ trong bảng việc")
	}
	return changed && err == nil, err
}

func (s *Service) write(ctx context.Context, u auth.User, kind, page string, edit live.EditFunc) error {
	name := map[string]string{KindCard: tasks.Kind.Name, KindTask: doc.Kind.Name}[kind]
	if name == "" {
		return errNoTick
	}
	_, err := s.d.Live.Update(ctx, u.ID, page, name, 1, edit)
	if errors.Is(err, live.ErrNotLive) {
		return pages.ErrNotFound
	}
	return err
}

func checkBlock(recs []live.Record, id string) (doc.Block, error) {
	blocks := doc.Load(recs).Blocks()
	i := slices.IndexFunc(blocks, func(b doc.Block) bool { return b.ID == id && b.Type == "check" })
	if i < 0 {
		return doc.Block{}, pages.ErrNotFound
	}
	return blocks[i], nil
}

func checkOps(id, checked string) []live.Op {
	return []live.Op{{Op: "patch", Coll: "blocks", ID: id, Fields: map[string]json.RawMessage{"checked": json.RawMessage(checked)}}}
}
