package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func (e testEnv) taskCard(c client, title, card, due string, who int64) string {
	c.t.Helper()
	p := c.createKind(title, tasks.Kind, `{"columns":[{"title":"Cần làm"},{"title":"Xong"}],"cards":[{"title":"`+card+`","column":0,"due":"`+due+`"}]}`)
	if _, err := e.live.View(context.Background(), c.user.ID, p.ID, tasks.Kind.Name); err != nil {
		c.t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE live_records SET data = json_set(data, '$.assignees', json_array(?)) WHERE page_id = ? AND coll = 'cards'`, who, p.ID); err != nil {
		c.t.Fatal(err)
	}
	return p.ID
}

func (e testEnv) cardOf(t *testing.T, page string) (id, column string) {
	t.Helper()
	if err := e.db.QueryRow(`SELECT id, json_extract(data, '$.column') FROM live_records WHERE page_id = ? AND coll = 'cards'`, page).Scan(&id, &column); err != nil {
		t.Fatal(err)
	}
	return id, column
}

func (c client) cookie(more string) string { return auth.SessionCookie + "=" + c.sess + "; " + more }

func (c client) swap(path string, v url.Values) *httptest.ResponseRecorder {
	return c.do(http.MethodPost, path, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", true, "HX-Request", "true")
}

func has(t *testing.T, where, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("%s lacks %s", where, w)
		}
	}
}

func lacks(t *testing.T, where, body string, bads ...string) {
	t.Helper()
	for _, w := range bads {
		if strings.Contains(body, w) {
			t.Errorf("%s has %s", where, w)
		}
	}
}

func TestMyWorkTicksAndTakesBack(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	id := e.taskCard(an, "Bảng chung", "gửi <b>thư</b>", "2020-01-02", an.user.ID)
	card, open := e.cardOf(t, id)
	body := an.get("/my-work").Body.String()
	has(t, "my work", body, "Quá hạn", "gửi &lt;b&gt;thư&lt;/b&gt;", `href="/a/`+id+`#card=`+card+`"`, "02/01/2020", `role="checkbox"`, `aria-current="page"`)
	lacks(t, "someone else's", binh.get("/my-work").Body.String(), "thư", "Bảng chung", id)

	v := url.Values{"kind": {"card"}, "page": {id}, "id": {card}}
	if w := binh.swap("/my-work/done", v); w.Code != http.StatusNotFound {
		t.Errorf("a stranger ticks = %d", w.Code)
	}
	w := an.swap("/my-work/done", v)
	body = w.Body.String()
	has(t, "after the tick", body, "Đã xong", "Hoàn tác", `name="column" value="`+open+`"`, "autofocus")
	lacks(t, "after the tick", body, "<html", `role="checkbox"`)
	if _, col := e.cardOf(t, id); w.Code != http.StatusOK || col == open {
		t.Errorf("tick = %d, column %s", w.Code, col)
	}
	var at string
	if err := e.db.QueryRow(`SELECT json_extract(data, '$.at') FROM live_records WHERE page_id = ? AND id = ?`, id, card).Scan(&at); err != nil {
		t.Fatal(err)
	}
	_, done := e.cardOf(t, id)
	v.Set("column", open)
	v.Set("at", at)
	v.Set("done_column", done)
	v.Set("done_at", at)
	has(t, "after the tick", body, `name="done_column" value="`+done+`"`, `name="done_at" value="`+at+`"`)
	has(t, "after undo", an.swap("/my-work/undo", v).Body.String(), "Đã hoàn tác", `role="checkbox"`, "thư")
	if _, col := e.cardOf(t, id); col != open {
		t.Errorf("undo left it in %s", col)
	}
	has(t, "a second undo", an.swap("/my-work/undo", v).Body.String(), "đã được thay đổi sau khi bạn đánh dấu xong")

	if err := e.ps.Lock(ctx, an.user, id); err != nil {
		t.Fatal(err)
	}
	lacks(t, "a locked page", an.get("/my-work").Body.String(), `role="checkbox"`)
	if w := an.swap("/my-work/done", v); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "chốt") {
		t.Errorf("tick on a locked page = %d %s", w.Code, w.Body)
	}
	if w := an.swap("/my-work/done", url.Values{"kind": {"read"}, "page": {id}, "id": {card}}); w.Code != http.StatusBadRequest {
		t.Errorf("tick of a page to read = %d", w.Code)
	}
}

func TestMyWorkFiltersByKind(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	e.taskCard(an, "Bảng chung", "gửi thư", "", an.user.ID)
	p := binh.create("Quy trình")
	if err := e.ps.SetShare(context.Background(), binh.user, p.ID, an.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ps.AskRead(context.Background(), binh.user, p.ID, pages.ReadAsk{Emails: []string{an.user.Email}}); err != nil {
		t.Fatal(err)
	}
	has(t, "all", an.get("/my-work").Body.String(), "gửi thư", "Quy trình", "Chưa có ngày")
	body := an.get("/my-work?kind=read").Body.String()
	has(t, "to read", body, "Quy trình", `href="/a/`+p.ID+`#reads"`)
	lacks(t, "to read", body, "gửi thư")
	if w := an.get("/my-work?kind=nothing"); w.Code != http.StatusBadRequest {
		t.Errorf("unknown kind = %d", w.Code)
	}
	if h := an.get("/my-work").Header().Get("Cache-Control"); h != "no-store" {
		t.Errorf("Cache-Control = %q", h)
	}
}

func TestTheZoneOfThePersonComesFromTheirBrowser(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	p := an.create("Kế hoạch")
	east, west := time.FixedZone("", 14*3600), time.FixedZone("", -11*3600)
	at := time.Now().Add(36 * time.Hour)
	if _, err := e.notes.AddReminder(context.Background(), e.ps, an.user.ID, notify.Reminder{PageID: p.ID, Note: "gọi", At: at}); err != nil {
		t.Fatal(err)
	}
	for name, loc := range map[string]*time.Location{"Pacific/Kiritimati": east, "Pacific/Pago_Pago": west} {
		month := at.In(loc).Format(time.DateOnly)
		body := an.get("/calendar?date="+month+"&day="+month, "Cookie", an.cookie("tz="+url.QueryEscape(name))).Body.String()
		has(t, name, body, `data-zone="`+name+`"`, `id="day"`, "gọi")
		lacks(t, name, body, "Chưa biết múi giờ")
	}
	for _, bad := range []string{"", "tz=Nowhere%2FLand", "tz=%zz", "tz=%22%3E%3Cscript%3E"} {
		body := an.get("/my-work", "Cookie", an.cookie(bad)).Body.String()
		has(t, bad, body, "Chưa biết múi giờ", "gọi")
		lacks(t, bad, body, `"><script>`)
	}
}

func TestGuestsHaveMyWorkAndTheCalendarOfTheirPages(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	shown, hidden := e.taskCard(an, "Bảng chung", "gửi thư", "2026-12-23", an.user.ID), e.taskCard(an, "Nội bộ", "việc kín", "2026-12-23", an.user.ID)
	if err := e.ps.InviteGuest(context.Background(), an.user, shown, "guest@out.example", "view", time.Now().AddDate(0, 0, 30)); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "guest@out.example")
	if _, err := e.db.Exec(`UPDATE live_records SET data = json_set(data, '$.assignees', json_array(?)) WHERE coll = 'cards'`, guest.user.ID); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/my-work", "/calendar?date=2026-12-23"} {
		w := guest.get(path)
		if w.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, w.Code)
		}
		has(t, path, w.Body.String(), "gửi thư")
		lacks(t, path, w.Body.String(), "việc kín", "Nội bộ", hidden, `role="checkbox"`, "kind=approval", "kind=read", `value="review_day"`)
	}
	if w := guest.get("/calendar?page=" + hidden); w.Code != http.StatusNotFound {
		t.Errorf("a hidden page = %d", w.Code)
	}
}

func TestCalendarShowsAMonthAWeekAndADay(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	id := e.taskCard(an, "Bảng chung", "gửi thư", "2026-12-23", an.user.ID)
	for i := range 4 {
		e.taskCard(an, "Bảng "+strconv.Itoa(i), "việc "+strconv.Itoa(i), "2026-12-23", 0)
	}
	body := an.get("/calendar?date=2026-12-10").Body.String()
	has(t, "month", body, "Tháng 12, 2026", `role="grid"`, "&#43;2 nữa", `data-date="2026-11-30"`, `data-date="2027-01-03"`, "date=2026-11-01", "date=2027-01-01", "day=2026-12-23")
	lacks(t, "month", body, `data-date="2027-01-04"`, `id="day"`, "gửi thư gửi thư")
	day := an.get("/calendar?date=2026-12-10&day=2026-12-23").Body.String()
	_, section, _ := strings.Cut(day, `id="day"`)
	has(t, "the day", section, "gửi thư", "việc 0", "việc 1", "việc 2", "việc 3", `href="/a/`+id+`#card=`)
	lacks(t, "the day", section, `role="checkbox"`)
	week := an.get("/calendar?view=week&date=2026-12-23").Body.String()
	has(t, "week", week, `data-date="2026-12-21"`, `data-date="2026-12-27"`, "date=2026-12-14", "date=2026-12-28", "việc 3")
	lacks(t, "week", week, `data-date="2026-12-20"`, "nữa</a>")
	mine := an.get("/calendar?date=2026-12-10&mine=1&kind=card&page=" + id).Body.String()
	has(t, "filtered", mine, "gửi thư", "mine=1", "kind=card", "page="+id, " checked", " selected")
	lacks(t, "filtered", mine, "việc 0")
	for _, odd := range []string{"0000-01-01", "9999-12-31", "2026-02-30", "x"} {
		if w := an.get("/calendar?date=" + odd); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `data-date="`+time.Now().Format(time.DateOnly)+`"`) {
			t.Errorf("date %s = %d", odd, w.Code)
		}
	}
	if w := an.get("/calendar?kind=read"); w.Code != http.StatusBadRequest {
		t.Errorf("unknown kind = %d", w.Code)
	}
}

func TestThePickedPageStaysInTheFilterWhenItHasNothingToShow(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	p := an.create("Quy định chung")
	body := an.get("/calendar?date=2026-12-10&page=" + p.ID).Body.String()
	has(t, "the filter", body, `<option value="`+p.ID+`" selected>Quy định chung</option>`)
	if n := strings.Count(body, `<option value="`+p.ID+`"`); n != 1 {
		t.Errorf("the page is offered %d times", n)
	}
}

func TestTheScreensWithAHundredBoards(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	today := time.Now().Format(time.DateOnly)
	tx, err := e.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for b := range 101 {
		id := fmt.Sprintf("%08d-0000-4000-8000-000000000000", b)
		for _, q := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO pages(id, title, owner_id, current_version, created_at, updated_at, live_kind) VALUES (?, ?, ?, 1, 1, 1, 'tasks')`, []any{id, fmt.Sprint("Bảng ", b), an.user.ID}},
			{`INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?, 1, 1, 1, 'tasks')`, []any{id}},
			{`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at) VALUES (?, 'columns', 'c', '{"at":"a0","title":"Cần làm"}', 1, 1, 1), (?1, 'columns', 'd', '{"at":"a1","title":"Xong"}', 1, 1, 1)`, []any{id}},
			{`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 60)
				INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at)
				SELECT ?, 'cards', 'k' || i, json_object('column', 'c', 'at', 'a0', 'title', 'Việc ' || i, 'due', iif(i <= 10, ?, '2025-01-01'), 'assignees', json_array(iif(i <= 10, ?, 999)), 'desc', json_array(json_object('t', ?))), 1 + i, 1, ? FROM n`,
				[]any{id, today, an.user.ID, strings.Repeat("mô tả dài ", 40), 1000 + b}},
		} {
			if _, err := tx.Exec(q.sql, q.args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	for path, stopped := range map[string]string{"/my-work": "hãy mở thẳng trang đó", "/calendar?mine=1": "lọc theo trang để xem đủ", "/calendar": "lọc theo trang để xem đủ"} {
		has(t, path+" with 101 boards", an.get(path).Body.String(), stopped)
	}
	if _, err := e.db.Exec(`UPDATE pages SET deleted_at = 1 WHERE title = 'Bảng 0'`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/my-work", "/calendar", "/calendar?view=week"} {
		an.get(path)
		start := time.Now()
		w := an.get(path)
		t.Logf("%s, 100 boards of 60 cards: %v, %d bytes", path, time.Since(start), w.Body.Len())
		lacks(t, path+" with 100 boards", w.Body.String(), "nên danh sách dừng ở đây", "nên lịch dừng ở đây")
	}
}

func TestMyWorkShowsTwoHundredAtFirst(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	id := e.taskCard(an, "Bảng", "đầu", "2020-01-01", an.user.ID)
	_, column := e.cardOf(t, id)
	if _, err := e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 449)
		INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at)
		SELECT ?, 'cards', 'x' || i, json_object('column', ?, 'at', 'a0', 'title', 'Việc ' || i, 'due', iif(i < 230, '2020-01-02', NULL), 'assignees', json_array(?)), 100 + i, 1, 1 FROM n`, id, column, an.user.ID); err != nil {
		t.Fatal(err)
	}
	rows := func(body string) int { return strings.Count(body, `role="checkbox"`) }
	first := an.get("/my-work").Body.String()
	has(t, "at first", first, "Quá hạn · 230", "Chưa có ngày · 220", "Xem thêm", `href="/my-work?show=400#more"`)
	if n := rows(first); n != 200 {
		t.Errorf("at first %d rows", n)
	}
	second := an.get("/my-work?show=400&kind=card").Body.String()
	has(t, "more", second, `id="more"`, `href="/my-work?kind=card&amp;show=600#more"`, `name="show" value="400"`)
	if n := rows(second); n != 400 {
		t.Errorf("more = %d rows", n)
	}
	all := an.get("/my-work?show=600").Body.String()
	lacks(t, "all", all, "Xem thêm")
	if n := rows(all); n != 450 {
		t.Errorf("all = %d rows", n)
	}
	for _, odd := range []string{"-5", "x", "0", "199"} {
		if n := rows(an.get("/my-work?show=" + odd).Body.String()); n != 200 {
			t.Errorf("show=%s = %d rows", odd, n)
		}
	}
	ticked := an.swap("/my-work/done", url.Values{"kind": {"card"}, "page": {id}, "id": {"x1"}, "show": {"400"}}).Body.String()
	if n := rows(ticked); n != 400 {
		t.Errorf("after a tick %d rows", n)
	}
}

func TestAMonthWithWorkOnlyInItsOuterDaysSaysSo(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	e.taskCard(an, "Bảng", "gửi thư", "2027-01-02", an.user.ID)
	has(t, "December", an.get("/calendar?date=2026-12-10").Body.String(), `<p class="text-sm text-muted md:hidden">Không có mục nào trong khoảng này.`)
	lacks(t, "January", an.get("/calendar?date=2027-01-10").Body.String(), "Không có mục nào trong khoảng này.")
}
