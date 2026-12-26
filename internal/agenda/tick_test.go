package agenda

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func (e *env) at(page, coll, id string) string {
	e.t.Helper()
	var s string
	e.check(e.d.QueryRow(`SELECT data FROM live_records WHERE page_id = ? AND coll = ? AND id = ?`, page, coll, id).Scan(&s))
	return s
}

func (e *env) untick(u auth.User, was Undo, want bool) {
	e.t.Helper()
	changed, err := e.Untick(ctx, u, was)
	e.check(err)
	if changed != want {
		e.t.Errorf("undo changed = %v, want %v", changed, want)
	}
}

func TestTickAndUndoGoThroughTheLivePathAsThePerson(t *testing.T) {
	e := newEnv(t)
	an, binh, chi := e.user("an@example.com"), e.user("binh@example.com"), e.user("chi@example.com")
	board := e.board(an, "Bảng", card("k2", "col2", ""))
	text := e.page(an, "doc", "Biên bản", `{"markdown":"mở đầu"}`)
	for _, id := range []string{board, text} {
		e.check(e.ps.SetShare(ctx, an, id, binh.Email, pages.RoleEdit))
		e.check(e.ps.SetShare(ctx, an, id, chi.Email, pages.RoleView))
	}
	e.set(an, board, "tasks", "cards", fmt.Sprintf(`k1 {"at":"a0V","title":"một","column":"col1","assignees":[%d]}`, binh.ID))
	e.set(an, text, "doc", "blocks", task("b1", "gửi thư", "2026-12-23", binh))
	was, block := e.at(board, "cards", "k1"), e.at(text, "blocks", "b1")
	for _, c := range []struct{ kind, page, id, coll, was string }{{KindCard, board, "k1", "cards", was}, {KindTask, text, "b1", "blocks", block}} {
		if _, err := e.Tick(ctx, chi, c.kind, c.page, c.id); !errors.Is(err, pages.ErrForbidden) {
			t.Errorf("%s by a viewer = %v", c.kind, err)
		}
		u, err := e.Tick(ctx, binh, c.kind, c.page, c.id)
		e.check(err)
		done := e.at(c.page, c.coll, c.id)
		var by int64
		e.check(e.d.QueryRow(`SELECT updated_by FROM live_records WHERE page_id = ? AND id = ?`, c.page, c.id).Scan(&by))
		if done == c.was || by != binh.ID || u.Title == "" {
			t.Errorf("%s: %s by %d, undo %+v", c.kind, done, by, u)
		}
		if again, err := e.Tick(ctx, binh, c.kind, c.page, c.id); err != nil || again != (Undo{}) {
			t.Errorf("%s twice = %+v %v", c.kind, again, err)
		}
		if _, err := e.Untick(ctx, chi, u); !errors.Is(err, pages.ErrForbidden) {
			t.Errorf("undo by a viewer = %v", err)
		}
		e.untick(binh, u, true)
		expect(t, c.kind+" after undo", e.at(c.page, c.coll, c.id), c.was)
		e.untick(binh, u, false)
		expect(t, c.kind+" after a second undo", e.at(c.page, c.coll, c.id), c.was)
		e.check(e.ps.Lock(ctx, an, c.page))
		if _, err := e.Tick(ctx, binh, c.kind, c.page, c.id); !errors.Is(err, pages.ErrLocked) {
			t.Errorf("%s on a locked page = %v", c.kind, err)
		}
		if _, err := e.Untick(ctx, binh, u); err != nil && !errors.Is(err, pages.ErrLocked) {
			t.Errorf("undo on a locked page = %v", err)
		}
		if _, err := e.Tick(ctx, binh, c.kind, c.page, "nothing"); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("no such %s = %v", c.kind, err)
		}
	}
	if _, err := e.Tick(ctx, binh, KindRead, text, "b1"); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a kind without a tick = %v", err)
	}
	if _, err := e.Tick(ctx, binh, KindCard, text, "b1"); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a document as a board = %v", err)
	}
}

func TestUndoRespectsWhatHappenedMeanwhile(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	board := e.page(an, "tasks", "Bảng", `{"columns":[{"title":"Cần làm"},{"title":"Đang làm"},{"title":"Xong"},{"title":"Lưu","done":1}]}`)
	e.set(an, board, "tasks", "cards", card("k1", "col1", "", an))
	u, err := e.Tick(ctx, an, KindCard, board, "k1")
	e.check(err)
	for _, column := range []string{"col3", "col4", "col2"} {
		e.set(an, board, "tasks", "cards", strings.Replace(card("k1", column, "", an), `"a0"`, `"a5"`, 1))
		moved := e.at(board, "cards", "k1")
		e.untick(an, u, false)
		expect(t, "a card moved to "+column, e.at(board, "cards", "k1"), moved)
	}

	u, err = e.Tick(ctx, an, KindCard, board, "k1")
	e.check(err)
	u.Column = "gone"
	if _, err := e.Untick(ctx, an, u); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a lost column = %v", err)
	}
	u.Column, u.At = "col1", "../x"
	if _, err := e.Untick(ctx, an, u); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a made-up place = %v", err)
	}
}

func TestABoardWithoutADoneColumnHasNoTick(t *testing.T) {
	e := newEnv(t)
	an := e.user("an@example.com")
	board := e.page(an, "tasks", "Bảng", `{"columns":[{"title":"Cần làm"}]}`)
	e.set(an, board, "tasks", "cards", card("k1", "col1", "2026-12-23", an))
	expect(t, "list", lines(e.mine(an)), "2026-12-23 card thẻ k1")
	if _, err := e.Tick(ctx, an, KindCard, board, "k1"); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("tick = %v", err)
	}
}

func TestATickOnAStaleScreenDoesNotFinishTheWorkOfSomeoneElse(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	board, text := e.board(an, "Bảng"), e.page(an, "doc", "Biên bản", `{"markdown":"mở đầu"}`)
	for _, id := range []string{board, text} {
		e.check(e.ps.SetShare(ctx, an, id, binh.Email, pages.RoleEdit))
	}
	e.set(an, board, "tasks", "cards", card("k1", "col1", "", binh))
	e.set(an, text, "doc", "blocks", task("b1", "gửi thư", "2026-12-23", binh))
	for _, c := range []struct{ kind, page, coll, id string }{{KindCard, board, "cards", "k1"}, {KindTask, text, "blocks", "b1"}} {
		before := e.at(c.page, c.coll, c.id)
		if _, err := e.Tick(ctx, an, c.kind, c.page, c.id); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%s of someone else = %v", c.kind, err)
		}
		expect(t, c.kind, e.at(c.page, c.coll, c.id), before)
	}
}
