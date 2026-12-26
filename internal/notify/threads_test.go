package notify

import (
	"context"
	"fmt"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type titledViewer map[string]pages.Page

func (f titledViewer) Access(_ context.Context, _ int64, id string) (pages.Page, error) {
	p, ok := f[id]
	if !ok {
		return pages.Page{}, pages.ErrNotFound
	}
	return p, nil
}

func (f titledViewer) VisibleTitles(context.Context, auth.User, []string) (map[string]string, error) {
	return nil, nil
}

func TestMyThreads(t *testing.T) {
	st, d, _ := newTestStore(t)
	ctx := context.Background()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES
		('p2', 1, 'Secret', 1, 0, 0, 'board'), ('p3', 1, 'Plain', 1, 0, 0, '')`)
	exec(`UPDATE pages SET live_kind = 'design' WHERE id = 'p1'`)
	rec := func(page, id string, at int64, data string) {
		exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?, 'comments', ?, ?, ?, 1, ?)`,
			page, id, data, at, at)
	}
	rec("p1", "t1", 10, `{"uid":2,"text":"của tôi"}`)
	rec("p1", "t2", 11, `{"uid":1,"text":"hỏi"}`)
	rec("p1", "r2", 20, `{"uid":2,"text":"đáp","parent":"t2"}`)
	rec("p1", "t3", 12, `{"uid":2,"text":"xong","resolved":true}`)
	rec("p1", "t4", 13, `{"uid":1,"text":"@b xem"}`)
	rec("p1", "t5", 14, `{"uid":1,"text":"không liên quan"}`)
	rec("p1", "t6", 15, `{"uid":1,"text":"đã xoá","gone":1}`)
	rec("p1", "r6", 16, `{"uid":2,"text":"trả lời","parent":"t6"}`)
	rec("p1", "t7", 17, `{"uid":1,"text":"đóng","resolved":1}`)
	rec("p1", "r7", 18, `{"uid":2,"text":"ok","parent":"t7"}`)
	rec("p2", "t1", 19, `{"uid":2,"text":"bí mật"}`)
	exec(`INSERT INTO page_comments(id, page_id, user_id, body, created_at) VALUES (5, 'p3', 2, 'cũ', 30), (6, 'p3', 1, 'mới nhất', 31),
		(7, 'p2', 2, 'ẩn', 40)`)
	rec("p1", "t8", 9, `{"uid":1,"text":"chào @~2 nhé"}`)
	rec("p1", "t9", 8, `{"uid":1,"text":"gửi x@b.com"}`)
	rec("p1", "r5", 7, `{"uid":1,"text":"@b đã xoá","parent":"t5","gone":1}`)
	exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) VALUES ('p4', 1, 'Nhắc', 1, 0, 0, '')`)
	exec(`INSERT INTO page_comments(id, page_id, user_id, body, created_at) VALUES (8, 'p4', 1, 'nhờ @b@example.com', 32)`)
	exec(`INSERT INTO attachments(id, page_id, uploader_id, name, size, content_type, created_at) VALUES (7, 'p3', 1, 'a.pdf', 1, 'application/pdf', 0), (9, 'p3', 1, 'b.pdf', 1, 'application/pdf', 0)`)
	exec(`INSERT INTO attachment_comments(id, attachment_id, parent_id, user_id, page_no, x, y, w, h, body, created_at) VALUES
		(1, 7, NULL, 2, 1, 0, 0, 1, 1, 'xem trang 1', 50), (2, 7, 1, 1, 1, 0, 0, 1, 1, 'đã sửa', 51), (3, 9, NULL, 1, 1, 0, 0, 1, 1, 'không liên quan', 52)`)
	if _, err := st.Insert(ctx, []Note{{UserID: 2, ActorID: 1, Kind: "mention", PageID: "p1", Ref: "tt4"},
		{UserID: 2, ActorID: 1, Kind: "reply", PageID: "p3", Ref: "f7"}, {UserID: 2, ActorID: 1, Kind: "mention", PageID: "p2", Ref: "tt9"}}); err != nil {
		t.Fatal(err)
	}

	pv := titledViewer{"p1": {ID: "p1", Title: "Thiết kế", LiveKind: "design"}, "p3": {ID: "p3", Title: "Plain"}, "p4": {ID: "p4", Title: "Nhắc"}}
	got, err := st.MyThreads(ctx, pv, 2, 50)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, th := range got {
		lines = append(lines, fmt.Sprintf("%s|%s|%s|%s|%s|%v", th.PageID, th.PageTitle, th.Kind, th.Ref, th.Snippet, th.Unread))
	}
	eq(t, lines,
		"p3|Plain||f7|đã sửa|true",
		"p4|Nhắc||c8|nhờ @b@example.com|false",
		"p3|Plain||c6|mới nhất|false",
		"p1|Thiết kế|design|tt2|hỏi|false",
		"p1|Thiết kế|design|tt4|@b xem|true",
		"p1|Thiết kế|design|tt1|của tôi|false",
		"p1|Thiết kế|design|tt8|chào @~2 nhé|false")
	exec(`DELETE FROM notifications`)
	if later, err := st.MyThreads(ctx, pv, 2, 50); err != nil || len(later) != len(got) {
		t.Fatalf("threads after the notes were purged = %d, want %d (%v)", len(later), len(got), err)
	}
}
