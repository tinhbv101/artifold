package tasks

import (
	"encoding/json"
	"errors"
	"slices"

	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

var (
	// ErrNoDoneColumn means that the board has no column whose cards count as finished.
	ErrNoDoneColumn = errors.New("the board has no done column")
	// ErrNoPlace means that a card cannot go back to the column or place it had.
	ErrNoPlace = errors.New("the card's former place is gone")
)

// Card finds a card with the column it is shown in.
func (b *Board) Card(id string) (Card, bool) {
	for col, cards := range b.cards {
		if i := slices.IndexFunc(cards, func(c Card) bool { return c.ID == id }); i >= 0 {
			c := cards[i]
			c.Column = col
			return c, true
		}
	}
	return Card{}, false
}

func (b *Board) column(id string) (Column, bool) {
	i := slices.IndexFunc(b.columns, func(c Column) bool { return c.ID == id })
	if i < 0 {
		return Column{}, false
	}
	return b.columns[i], true
}

func moveOps(id, column, at string) ([]live.Op, error) {
	col, err1 := doc.Marshal(column)
	pos, err2 := doc.Marshal(at)
	return []live.Op{{Op: "patch", Coll: "cards", ID: id, Fields: map[string]json.RawMessage{"column": col, "at": pos}}}, errors.Join(err1, err2)
}

// DoneOps moves a card to the end of the first done column and names that place; a card that is in one already needs nothing.
func DoneOps(b *Board, id string) (ops []live.Op, column, at string, err error) {
	c, ok := b.Card(id)
	if !ok {
		return nil, "", "", pages.ErrNotFound
	}
	target := slices.IndexFunc(b.columns, Column.IsDone)
	if target < 0 {
		return nil, "", "", ErrNoDoneColumn
	}
	if col, _ := b.column(c.Column); col.IsDone() {
		return nil, "", "", nil
	}
	last := ""
	if cards := b.cards[b.columns[target].ID]; len(cards) > 0 {
		last = cards[len(cards)-1].At
	}
	if at, err = sheet.KeyBetween(last, ""); err != nil {
		return nil, "", "", err
	}
	column = b.columns[target].ID
	ops, err = moveOps(id, column, at)
	return ops, column, at, err
}

// ReopenOps moves a finished card back to the open column and place it had; a card that is open again needs nothing.
func ReopenOps(b *Board, id, column, at string) ([]live.Op, error) {
	c, ok := b.Card(id)
	if !ok {
		return nil, pages.ErrNotFound
	}
	if col, _ := b.column(c.Column); !col.IsDone() {
		return nil, nil
	}
	if col, ok := b.column(column); !ok || col.IsDone() || !sheet.ValidKey(at) {
		return nil, ErrNoPlace
	}
	return moveOps(id, column, at)
}

// DoneCount counts the cards in done columns and all cards.
func (b *Board) DoneCount() (done, all int) {
	for _, c := range b.columns {
		n := len(b.cards[c.ID])
		if all += n; c.IsDone() {
			done += n
		}
	}
	return done, all
}
