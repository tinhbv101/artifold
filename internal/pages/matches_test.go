package pages

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
)

func (e *env) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := e.svc.db.Exec(q, args...); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
}

func (e *env) matches(t *testing.T, u auth.User, f ListFilter) []Match {
	t.Helper()
	ms, err := e.svc.Matches(context.Background(), u, f, 20)
	if err != nil {
		t.Fatal(err)
	}
	return ms
}

func (e *env) paths(t *testing.T, u auth.User, q string) []string {
	t.Helper()
	out := []string{}
	for _, m := range e.matches(t, u, ListFilter{Tab: TabAll, Query: q}) {
		out = append(out, m.Path())
	}
	slices.Sort(out)
	return out
}

func (e *env) same(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, append([]string{}, want...)) {
		t.Errorf("%s: %q, want %q", what, got, want)
	}
}

func (e *env) readFile(t *testing.T, attachment int64, text string) {
	t.Helper()
	ctx := context.Background()
	f, ok, err := e.svc.NextFile(ctx, true)
	if err != nil || !ok || f.AttachmentID != attachment {
		t.Fatalf("next file %+v %v %v, want attachment %d", f, ok, err, attachment)
	}
	must(t, e.svc.StoreFileText(ctx, f, text))
}

func (e *env) live(t *testing.T, pageID, kind string) {
	t.Helper()
	e.exec(t, `UPDATE pages SET live_kind = ? WHERE id = ?`, kind, pageID)
	e.exec(t, `INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?1, 0, 0, 0, ?2) ON CONFLICT(page_id) DO UPDATE SET kind = ?2`, pageID, kind)
}

func (e *env) record(t *testing.T, pageID, coll, id, data string) {
	t.Helper()
	e.exec(t, `INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES (?1, ?2, ?3, nullif(?4, ''), 1, 1, 1, ?4 = '')
		ON CONFLICT(page_id, coll, id) DO UPDATE SET data = excluded.data, deleted = excluded.deleted`, pageID, coll, id, data)
}

func TestMatchesFollowPageAccess(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	at := a.add(t, a.owner, "hop-dong.pdf", pdfBytes)
	a.readFile(t, at.ID, "Trang một\fĐiều khoản nghiệm thu <b>đợt</b> hai")
	_, err := a.svc.AddComment(ctx, a.owner, a.page.ID, "nghiệm thu xong chưa")
	must(t, err)
	ac, err := a.svc.AddAttachmentComment(ctx, a.owner.ID, a.page.ID, at.ID, AttachmentCommentIn{PageNo: 1, W: 0.1, H: 0.1, Body: "Nghiệm thu ở đây"})
	must(t, err)
	base := "/a/" + a.page.ID
	all := []string{base + "#comments", fmt.Sprintf("%s/attachments/%d?comment=%d", base, at.ID, ac.ID), fmt.Sprintf("%s/attachments/%d?page=2", base, at.ID)}
	a.same(t, "owner", a.paths(t, a.owner, "nghiem THU"), all...)
	a.same(t, "viewer", a.paths(t, a.viewer, "nghiệm"), all...)
	a.same(t, "stranger", a.paths(t, a.stranger, "nghiệm"))
	a.same(t, "other words", a.paths(t, a.owner, "nghiệm thu vắng"))
	a.same(t, "no words", a.paths(t, a.owner, `"*`))
	for _, m := range a.matches(t, a.owner, ListFilter{Tab: TabAll, Query: "nghiệm thu"}) {
		if m.PageTitle != "p" || len(m.SnippetMatch) != 2 || !strings.EqualFold(m.Snippet[m.SnippetMatch[0]:m.SnippetMatch[1]], "nghiệm") || (m.Kind == MatchFile && (m.File != "hop-dong.pdf" || m.PageNo != 2)) {
			t.Errorf("match %+v", m)
		}
	}

	must(t, a.svc.RemoveShare(ctx, a.owner, a.page.ID, a.viewer.Email))
	a.same(t, "unshared", a.paths(t, a.viewer, "nghiệm"))
	a.realClock()
	g := a.guest(t, "guest@y.com")
	must(t, a.svc.InviteGuest(ctx, a.owner, a.page.ID, g.Email, "view", time.Now().Add(time.Hour)))
	a.same(t, "guest", a.paths(t, g, "nghiệm"), all...)
	a.exec(t, `UPDATE page_guests SET expires_at = 1`)
	a.same(t, "expired guest", a.paths(t, g, "nghiệm"))

	must(t, a.svc.Delete(ctx, a.owner, a.page.ID))
	a.same(t, "trashed", a.paths(t, a.owner, "nghiệm"))
	if ms := a.matches(t, a.owner, ListFilter{Tab: TabTrash, Query: "nghiệm"}); len(ms) != 0 {
		t.Errorf("trash tab: %+v", ms)
	}
	must(t, a.svc.Restore(ctx, a.owner, a.page.ID, ""))
	a.same(t, "restored", a.paths(t, a.owner, "nghiệm"), all...)
	must(t, a.svc.DeleteAttachment(ctx, a.owner, a.page.ID, at.ID))
	a.same(t, "file deleted", a.paths(t, a.owner, "nghiệm"), base+"#comments")
}

func TestMatchesFilterBeforeTheLimit(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	_, err := a.svc.AddComment(ctx, a.owner, a.page.ID, "kiểm kê")
	must(t, err)
	hidden := a.create(t, a.owner, "private")
	a.clock.add(time.Hour)
	for range 30 {
		_, err := a.svc.AddComment(ctx, a.owner, hidden.ID, "kiểm kê")
		must(t, err)
	}
	a.same(t, "viewer", a.paths(t, a.viewer, "kiểm kê"), "/a/"+a.page.ID+"#comments")
	if ms := a.matches(t, a.owner, ListFilter{Tab: TabAll, Query: "kiểm kê"}); len(ms) != 20 {
		t.Errorf("%d matches, want the limit", len(ms))
	}
	if ms := a.matches(t, a.owner, ListFilter{Tab: TabShared, Query: "kiểm kê"}); len(ms) != 0 {
		t.Errorf("another tab: %+v", ms)
	}
}

func TestMatchesPutWholeWordsFirstThenNewest(t *testing.T) {
	a := newAttEnv(t)
	for _, body := range []string{"an toàn", "ánh sáng", "an ninh"} {
		a.clock.add(time.Hour)
		_, err := a.svc.AddComment(context.Background(), a.owner, a.page.ID, body)
		must(t, err)
	}
	var got []string
	for _, m := range a.matches(t, a.owner, ListFilter{Tab: TabAll, Query: "an"}) {
		got = append(got, m.Snippet)
	}
	a.same(t, "order", got, "an ninh", "an toàn", "ánh sáng")
}

func TestMatchesOfPageAndGuestComments(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	here := "/a/" + a.page.ID + "#comments"
	c, err := a.svc.AddComment(ctx, a.viewer, a.page.ID, "chuyển kho")
	must(t, err)
	a.exec(t, `INSERT INTO page_comments(page_id, user_id, body, created_at, bot_name) VALUES (?, ?, 'trợ lý trả lời', 1, 'Trợ lý')`, a.page.ID, a.owner.ID)
	a.same(t, "bot", a.paths(t, a.editor, "trợ lý"), here)
	must(t, a.svc.DeleteComment(ctx, a.viewer, a.page.ID, c.ID))
	a.same(t, "deleted", a.paths(t, a.owner, "chuyển kho"))

	a.exec(t, `INSERT INTO page_guest_comments(page_id, name, body, created_at) VALUES (?, 'khách', 'góp ý ngoài', 1)`, a.page.ID)
	a.same(t, "from a visitor", a.paths(t, a.viewer, "góp ý"), here)
	a.exec(t, `UPDATE page_guest_comments SET hidden = 1`)
	a.same(t, "hidden", a.paths(t, a.owner, "góp ý"))
	a.exec(t, `UPDATE page_guest_comments SET hidden = 0`)
	a.same(t, "shown again", a.paths(t, a.owner, "góp ý"), here)
}

func TestMatchesOfLiveComments(t *testing.T) {
	a := newAttEnv(t)
	id := a.page.ID
	thread := func(c string) string { return "/a/" + id + "#thread=" + c }
	for _, k := range []struct{ kind, coll, anchor string }{{"doc", "blocks", "block"}, {"tasks", "cards", "card"}, {"db", "rows", "row"}, {"design", "artboards", "board"}} {
		t.Run(k.kind, func(t *testing.T) {
			a.live(t, id, k.kind)
			a.record(t, id, k.coll, "x1", `{"v":1}`)
			a.record(t, id, "comments", "r1", `{"`+k.anchor+`":"x1","text":"mốc giao hàng"}`)
			a.record(t, id, "comments", "r2", `{"`+k.anchor+`":"x1","parent":"r1","text":"giao hàng thứ hai","guest":1}`)
			a.same(t, "thread", a.paths(t, a.viewer, "giao hàng"), thread("r1"), thread("r1"))
			a.same(t, "stranger", a.paths(t, a.stranger, "giao hàng"))
			a.record(t, id, "comments", "r1", `{"`+k.anchor+`":"x1","text":"mốc giao hàng","resolved":1}`)
			a.same(t, "resolved", a.paths(t, a.viewer, "giao hàng"), thread("r1"), thread("r1"))
			a.record(t, id, "comments", "r2", `{"`+k.anchor+`":"x1","parent":"r1","text":"giao hàng thứ hai","gone":1}`)
			a.same(t, "reply gone", a.paths(t, a.viewer, "giao hàng"), thread("r1"))
			a.record(t, id, "comments", "r2", `{"`+k.anchor+`":"x1","parent":"r1","text":"giao hàng thứ hai"}`)
			a.record(t, id, "comments", "r1", `{"`+k.anchor+`":"x1","text":"mốc giao hàng","gone":1}`)
			a.same(t, "root gone", a.paths(t, a.viewer, "giao hàng"))
			a.record(t, id, "comments", "r1", `{bad`)
			a.same(t, "root broken", a.paths(t, a.viewer, "giao hàng"))
			a.record(t, id, "comments", "r1", ``)
			a.same(t, "root deleted", a.paths(t, a.viewer, "giao hàng"))
			a.record(t, id, "comments", "r1", `{"`+k.anchor+`":"x1","text":"mốc giao hàng"}`)
			a.record(t, id, k.coll, "x1", ``)
			a.same(t, "anchor deleted", a.paths(t, a.viewer, "giao hàng"))
			a.record(t, id, k.coll, "x1", `{"v":2}`)
			a.same(t, "anchor back", a.paths(t, a.viewer, "giao hàng"), thread("r1"), thread("r1"))
			a.live(t, id, "")
			a.same(t, "plain again", a.paths(t, a.viewer, "giao hàng"))
			a.live(t, id, "sheet")
			a.same(t, "a kind without comments", a.paths(t, a.viewer, "giao hàng"))
			a.exec(t, `UPDATE pages SET live_kind = ? WHERE id = ?`, k.kind, id)
			a.same(t, "records of another kind", a.paths(t, a.viewer, "giao hàng"))
		})
	}
	a.live(t, id, "design")
	a.record(t, id, "artboards", "x1", `{"gone":1}`)
	a.same(t, "artboard gone", a.paths(t, a.viewer, "giao hàng"))
}

func TestMatchesOfBoardComments(t *testing.T) {
	a := newAttEnv(t)
	id := a.page.ID
	a.live(t, id, "board")
	a.record(t, id, "comments", "r1", `{"x":1,"y":2,"text":"dời lịch họp"}`)
	a.record(t, id, "comments", "r2", `{"el":"e1","text":"đổi lịch họp"}`)
	both := []string{"/a/" + id + "#thread=r1", "/a/" + id + "#thread=r2"}
	a.same(t, "element already deleted", a.paths(t, a.viewer, "lịch họp"), both...)
	a.record(t, id, "elements", "e1", `{"type":"sticky","text":"\"hidden\""}`)
	a.same(t, "element", a.paths(t, a.viewer, "lịch họp"), both...)
	a.record(t, id, "elements", "e1", `{"type":"sticky","hidden":1}`)
	a.same(t, "hidden note", a.paths(t, a.viewer, "lịch họp"), both[0])
}

func TestReadingFilesSurvivesCrashes(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	a.add(t, a.owner, "a.png", pngBytes)
	pdf := a.add(t, a.owner, "a.pdf", pdfBytes)
	txt := a.add(t, a.owner, "a.txt", []byte("chữ thường"))
	next := func(readsPDF bool, want int64) FileRead {
		t.Helper()
		f, ok, err := a.svc.NextFile(ctx, readsPDF)
		if err != nil || ok != (want != 0) || f.AttachmentID != want {
			t.Fatalf("next = %+v %v %v, want %d", f, ok, err, want)
		}
		return f
	}
	counts := func(want FileCounts) {
		t.Helper()
		if got, err := a.svc.FileCounts(ctx); err != nil || got != want {
			t.Errorf("counts %+v %v, want %+v", got, err, want)
		}
	}
	counts(FileCounts{Waiting: 1, WaitingPDF: 1})
	next(false, txt.ID)
	next(false, txt.ID)
	next(false, txt.ID)
	next(false, 0)
	counts(FileCounts{WaitingPDF: 1, Unreadable: 1})

	f := next(true, pdf.ID)
	must(t, a.svc.PutBackFile(ctx, f))
	f = next(true, pdf.ID)
	must(t, a.svc.PutBackFile(ctx, f))
	f = next(true, pdf.ID)
	file, err := a.svc.OpenFileRead(f)
	must(t, err)
	defer file.Close()
	if b, err := io.ReadAll(file); err != nil || !bytes.Equal(b, pdfBytes) {
		t.Errorf("file = %q %v", b, err)
	}
	must(t, a.svc.StoreFileText(ctx, f, "  \f\n "))
	counts(FileCounts{Unreadable: 1, Empty: 1})
	next(true, 0)

	late := a.add(t, a.owner, "b.txt", []byte("muộn"))
	f = next(true, late.ID)
	must(t, a.svc.DeleteAttachment(ctx, a.owner, a.page.ID, late.ID))
	other := a.create(t, a.owner, "other")
	again, err := a.svc.AddAttachment(ctx, a.owner, other.ID, "c.txt", strings.NewReader("khác"))
	must(t, err)
	must(t, a.svc.StoreFileText(ctx, f, "chữ của tệp đã xoá"))
	a.same(t, "text of a deleted file", a.paths(t, a.owner, "chữ của tệp"))
	f = next(true, again.ID)
	must(t, a.svc.FailFile(ctx, f))
	next(true, 0)
	counts(FileCounts{Unreadable: 2, Empty: 1})

	must(t, a.svc.Delete(ctx, a.owner, other.ID))
	kept := a.add(t, a.owner, "d.txt", []byte("còn"))
	must(t, a.svc.Delete(ctx, a.owner, a.page.ID))
	next(true, 0)
	must(t, a.svc.Restore(ctx, a.owner, a.page.ID, ""))
	next(true, kept.ID)
}

func TestMatchesInLongFilesAreFast(t *testing.T) {
	a := newAttEnv(t)
	ctx := context.Background()
	for _, c := range []struct{ row, query string }{{"Hà Nội,xong\n", "hà nội"}, {"a ", "a"}, {"a ", strings.Repeat("a.", 1000)}, {"nguyễn văn an,hà nội,đã xong\n", "nguyễn hà xong"}} {
		at := a.add(t, a.owner, "a.csv", []byte("x"))
		f, ok, err := a.svc.NextFile(ctx, true)
		if err != nil || !ok || f.AttachmentID != at.ID {
			t.Fatalf("next %+v %v %v", f, ok, err)
		}
		start := time.Now()
		must(t, a.svc.StoreFileText(ctx, f, strings.Repeat(c.row, 1<<20/len(c.row))))
		stored := time.Since(start)
		start = time.Now()
		ms := a.matches(t, a.owner, ListFilter{Tab: TabAll, Query: c.query})
		took := time.Since(start)
		t.Logf("%.20q: stored in %v, found in %v", c.query, stored, took)
		if len(ms) != 1 || ms[0].Snippet == "" || len(ms[0].SnippetMatch) != 2 {
			t.Errorf("%.20q: %+v", c.query, ms)
		}
		if took > time.Second {
			t.Errorf("%.20q took %v", c.query, took)
		}
		must(t, a.svc.DeleteAttachment(ctx, a.owner, a.page.ID, at.ID))
	}
}
