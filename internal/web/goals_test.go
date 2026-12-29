package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/audit"
	"teampages/internal/goals"
	"teampages/internal/live/sheet"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func goalValues(more url.Values) url.Values {
	v := url.Values{"title": {"Bán <b>hàng</b>"}, "result": {"Doanh thu"}, "unit": {"tr"}, "start": {"0"}, "target": {"2000"}, "value": {"1234.5"}}
	for k, s := range more {
		v[k] = s
	}
	return v
}

func (c client) goal(t *testing.T, in url.Values) string {
	t.Helper()
	w := c.form("/goals", in)
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/goals/") {
		t.Fatalf("add = %d %q %s", w.Code, to, w.Body)
	}
	return to
}

var (
	resultPath  = regexp.MustCompile(`href="(/goals/[A-Z0-9]+/results/[A-Z0-9]+)"`)
	confirmWith = regexp.MustCompile(`name="confirm" value="([0-9a-f]+)"`)
)

func firstMatch(t *testing.T, re *regexp.Regexp, body string) string {
	t.Helper()
	m := re.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("%s is not in %s", re, body)
	}
	return m[1]
}

func (e testEnv) secretSheet(t *testing.T, c client) string {
	t.Helper()
	p, err := e.ps.Create(context.Background(), c.user, "Lương kín", []pages.File{{Path: "index.html", Data: []byte(`<script src="` + sheet.Kind.Marker + `"></script>`)}, {Path: sheet.Kind.SeedFile, Data: []byte(`[{"set":"B2","input":500}]`)}})
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func TestGoalScreens(t *testing.T) {
	e := newTestEnv(t)
	an, binh, chi := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com")
	path := an.goal(t, goalValues(url.Values{"owner": {idOf(binh)}, "note": {"Dòng <i>một</i>"}}))
	body := an.get(path).Body.String()
	lacksNone(t, "the author's screen", body, "Bán &lt;b&gt;hàng&lt;/b&gt;", "Dòng &lt;i&gt;một&lt;/i&gt;", "1.234,5", "2.000", "62%", path+"/edit", path+"/checkins", "Cả đội", "<polyline", `role="img"`)
	kr := firstMatch(t, resultPath, body)
	lacksNone(t, "the list", chi.get("/goals").Body.String(), path, "62%", "/goals/new", "/help/goals", "Nhắc tôi")
	if strings.Contains(chi.get("/goals?mine=1").Body.String(), path) || !strings.Contains(binh.get("/goals?mine=1").Body.String(), path) {
		t.Error("the filter of one's own goals is wrong")
	}
	lacksAll(t, "a reader's screen", chi.get(path).Body.String(), path+"/edit", path+"/checkins", kr, path+"/delete")
	for _, p := range []string{path + "/edit", path + "/results/new", kr, kr + "/source"} {
		if w := chi.get(p); w.Code != http.StatusForbidden {
			t.Errorf("a reader opens %s: %d", p, w.Code)
		}
	}
	for p, v := range map[string]url.Values{path: goalValues(nil), path + "/delete": {}, path + "/checkins": {"status": {"at_risk"}}, path + "/results": goalValues(nil), kr: goalValues(nil), kr + "/value": {"value": {"1"}}, kr + "/delete": {}, kr + "/unbind": {}} {
		if w := chi.form(p, v); w.Code != http.StatusForbidden {
			t.Errorf("a reader posts %s: %d", p, w.Code)
		}
	}
	ok := func(c client, to string, v url.Values) {
		t.Helper()
		if w := c.form(to, v); w.Code != http.StatusSeeOther || w.Header().Get("Location") != path {
			t.Errorf("%s = %d %s", to, w.Code, w.Body)
		}
	}
	ok(binh, path+"/checkins", url.Values{"status": {"at_risk"}, "note": {"Chậm <b>hai</b> ngày"}})
	ok(binh, kr+"/value", url.Values{"value": {"1999.9"}})
	ok(binh, path+"/results", url.Values{"result": {"Khiếu nại"}, "start": {"50"}, "target": {"10"}, "value": {""}})
	lacksNone(t, "after a week", chi.get(path).Body.String(), "Có rủi ro", "Chậm &lt;b&gt;hai&lt;/b&gt; ngày", "1.999,9", "99%", "Khiếu nại", "Chưa có số", "50%")
	for _, bad := range []struct {
		path  string
		in    url.Values
		wants string
	}{{"/goals", goalValues(url.Values{"target": {"0"}}), "phải khác số ban đầu"}, {"/goals", goalValues(url.Values{"title": {" "}}), "tên mục tiêu"}, {path + "/results", goalValues(url.Values{"target": {"x"}}), "1.234,5"}, {kr, goalValues(url.Values{"start": {"2000"}}), "phải khác số ban đầu"}, {kr, goalValues(url.Values{"value": {""}, "was": {"1999.9"}}), "1.234,5"}} {
		w := an.form(bad.path, bad.in)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), bad.wants) || !strings.Contains(w.Body.String(), `value="Doanh thu"`) {
			t.Errorf("%s with %v = %d %s", bad.path, bad.in, w.Code, w.Body)
		}
	}
	version := firstMatch(t, regexp.MustCompile(`name="version" value="(\d+)"`), an.get(path+"/edit").Body.String())
	ok(an, path, url.Values{"title": {"Lần một"}, "owner": {idOf(binh)}, "version": {version}})
	if w := binh.form(path, url.Values{"title": {"Lần hai"}, "owner": {idOf(binh)}, "version": {version}}); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Lần một") || !strings.Contains(w.Body.String(), "Lần hai") {
		t.Errorf("an old form = %d %s", w.Code, w.Body)
	}
	if w := an.form(path+"/delete", url.Values{}); w.Code != http.StatusSeeOther || chi.get(path).Code != http.StatusNotFound {
		t.Errorf("delete = %d", w.Code)
	}
	if w := binh.form("/goals/reminder", url.Values{"on": {"1"}}); w.Code != http.StatusSeeOther || !strings.Contains(binh.get("/goals").Body.String(), "Tắt nhắc") {
		t.Errorf("reminder = %d", w.Code)
	}
	if _, err := e.notes.Insert(context.Background(), []notify.Note{notify.GoalNote(binh.user.ID, 2)}); err != nil {
		t.Fatal(err)
	}
	lacksNone(t, "the notices", binh.get("/activity").Body.String(), "Đến lúc cập nhật", `href="/goals?mine=1"`)
	log := e.login(t, "admin@example.com").get("/admin/audit?action=goal_delete").Body.String()
	lacksNone(t, "the audit log", log, "Lần một")
}

func TestGoalsAreNotForGuestsAndHiddenOnesLookLikeNone(t *testing.T) {
	e := newTestEnv(t)
	an, chi := e.login(t, "an@example.com"), e.login(t, "chi@example.com")
	ws, err := e.ps.CreateWorkspace(context.Background(), e.login(t, "admin@example.com").user, "Kín")
	if err == nil {
		err = e.ps.AddWorkspaceMember(context.Background(), e.login(t, "admin@example.com").user, ws.ID, an.user.ID, 0)
	}
	page := e.secretSheet(t, an)
	if err == nil {
		err = e.ps.InviteGuest(context.Background(), an.user, page, "guest@out.test", "view", time.Now().Add(time.Hour))
	}
	if err != nil {
		t.Fatal(err)
	}
	team, hidden := an.goal(t, goalValues(nil)), an.goal(t, goalValues(url.Values{"workspace": {strconv.FormatInt(ws.ID, 10)}}))
	kr := firstMatch(t, resultPath, an.get(hidden).Body.String())
	guest := e.loginGuest(t, "guest@out.test")
	for _, path := range []string{"/goals", "/goals/new", team, team + "/edit"} {
		if w := guest.get(path); w.Code != http.StatusNotFound {
			t.Errorf("a guest opens %s: %d", path, w.Code)
		}
	}
	for path, in := range map[string]url.Values{"/goals": goalValues(nil), "/goals/reminder": {"on": {"1"}}, team + "/checkins": {"status": {"at_risk"}}, team + "/delete": {}} {
		if w := guest.form(path, in); w.Code != http.StatusNotFound {
			t.Errorf("a guest posts %s: %d", path, w.Code)
		}
	}
	lacksAll(t, "the people to choose", an.get("/goals/new").Body.String(), "guest@out.test")
	for _, path := range []string{hidden, hidden + "/edit", kr, kr + "/source"} {
		if w := chi.get(path); w.Code != http.StatusNotFound {
			t.Errorf("a hidden goal at %s: %d", path, w.Code)
		}
	}
	for _, path := range []string{hidden, hidden + "/checkins", hidden + "/delete", kr, kr + "/value", kr + "/source", kr + "/unbind"} {
		if w := chi.form(path, goalValues(nil)); w.Code != http.StatusNotFound {
			t.Errorf("a post to a hidden goal at %s: %d", path, w.Code)
		}
	}
}

func TestBindingOnTheScreenAsksFirst(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	path := an.goal(t, goalValues(url.Values{"owner": {idOf(binh)}}))
	kr := firstMatch(t, resultPath, an.get(path).Body.String())
	page := e.secretSheet(t, an)
	in := url.Values{"page": {"https://app.example.test/a/" + page}, "from": {"cell"}, "cell": {"B2"}, "column": {"không dùng"}}
	w := an.form(kr+"/source", in)
	asked := w.Body.String()
	if w.Code != http.StatusConflict {
		t.Fatalf("bind = %d %s", w.Code, asked)
	}
	lacksNone(t, "the question", asked, "Lương kín", "B2", "Cả đội", "500")
	if strings.Contains(an.get(path).Body.String(), "Lương kín") {
		t.Error("bound before the answer")
	}
	in.Set("confirm", firstMatch(t, confirmWith, asked))
	if w := an.form(kr+"/source", in); w.Code != http.StatusSeeOther {
		t.Fatalf("answered = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "the binder's screen", an.get(path).Body.String(), "Lương kín", "B2", `href="/a/`+page+`"`, "500", "25%", kr+"/unbind")
	seen := binh.get(path).Body.String()
	lacksNone(t, "the screen of someone who cannot open the source", seen, "500", "25%", "an@example.com", kr+"/unbind")
	lacksAll(t, "the screen of someone who cannot open the source", seen+binh.get("/goals").Body.String()+binh.get(kr).Body.String()+binh.get(kr+"/source").Body.String(), "Lương kín", page, "ô B2", `value="B2"`, kr+"/value")
	if w := binh.form(kr+"/source", in); w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "Lương kín") {
		t.Errorf("someone else binds = %d %s", w.Code, w.Body)
	}
	if w := binh.form(kr, goalValues(url.Values{"result": {"Tên mới"}, "value": {"9"}})); w.Code != http.StatusSeeOther {
		t.Errorf("an edit = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "after an edit", binh.get(path).Body.String(), "Tên mới", "500", "an@example.com")
	if err := e.store.RemoveAllowed(context.Background(), "an@example.com"); err != nil {
		t.Fatal(err)
	}
	stopped := binh.get(path).Body.String()
	lacksNone(t, "after the binder left", stopped, "đã dừng", "an@example.com", "Chưa tính")
	lacksAll(t, "after the binder left", stopped, "500", "<polyline")
	if w := binh.form(kr+"/unbind", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("unbind = %d", w.Code)
	}
	lacksNone(t, "after unbinding", binh.get(path).Body.String(), kr+"/value", "Chưa có số")
}

func TestMovingAGoalOnTheScreenAsksTheBinder(t *testing.T) {
	e := newTestEnv(t)
	an, boss := e.login(t, "an@example.com"), e.login(t, "admin@example.com")
	ws, err := e.ps.CreateWorkspace(context.Background(), boss.user, "Kinh doanh")
	if err == nil {
		err = e.ps.AddWorkspaceMember(context.Background(), boss.user, ws.ID, an.user.ID, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(ws.ID, 10)
	path := an.goal(t, goalValues(url.Values{"workspace": {id}}))
	kr := firstMatch(t, resultPath, an.get(path).Body.String())
	in := url.Values{"page": {e.secretSheet(t, an)}, "from": {"cell"}, "cell": {"B2"}}
	asked := an.form(kr+"/source", in).Body.String()
	lacksNone(t, "the question", asked, "Kinh doanh")
	in.Set("confirm", firstMatch(t, confirmWith, asked))
	an.form(kr+"/source", in)
	if w := boss.get(path); w.Code != http.StatusNotFound {
		t.Errorf("an administrator outside the workspace sees it: %d", w.Code)
	}
	move := url.Values{"title": {"Mở rộng"}, "owner": {idOf(an)}, "workspace": {""}, "version": {"1"}}
	w := an.form(path, move)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "Lương kín") || !strings.Contains(w.Body.String(), "Cả đội") || boss.get(path).Code != http.StatusNotFound {
		t.Fatalf("moving = %d %s", w.Code, w.Body)
	}
	move.Set("confirm", firstMatch(t, confirmWith, w.Body.String()))
	if w := an.form(path, move); w.Code != http.StatusSeeOther || !strings.Contains(boss.get(path).Body.String(), "500") {
		t.Errorf("moved = %d %s", w.Code, w.Body)
	}
}

func TestTheChartOfAResult(t *testing.T) {
	first, last := "2026-10-01", "2026-12-31"
	at := func(day string, v float64) goals.Point { return goals.Point{Day: day, Value: v} }
	for _, c := range []struct {
		name   string
		points []goals.Point
		want   string
	}{
		{"one day", []goals.Point{at(first, 0)}, "4,56"},
		{"start to target", []goals.Point{at(first, 0), at(last, 100)}, "4,56 296,4"},
		{"beyond the target", []goals.Point{at(first, 0), at(last, 200)}, "4,56 296,4"},
		{"flat", []goals.Point{at(first, 50), at(last, 50)}, "4,30 296,30"},
	} {
		if got := goalLine(first, last, 0, 100, c.points); got.Line != c.want {
			t.Errorf("%s = %q, want %q", c.name, got.Line, c.want)
		}
	}
	if got := goalLine(first, last, 100, 0, []goals.Point{at(first, 100), at(last, 0)}); got.Line != "4,4 296,56" || got.Target != 56 {
		t.Errorf("a falling target = %+v", got)
	}
}

func TestAClosedGoalOnTheScreen(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	path := an.goal(t, goalValues(url.Values{"owner": {idOf(binh)}}))
	kr := firstMatch(t, resultPath, an.get(path).Body.String())
	page := e.secretSheet(t, an)
	in := url.Values{"page": {page}, "from": {"cell"}, "cell": {"B2"}}
	asked := an.form(kr+"/source", in).Body.String()
	lacksNone(t, "the question", asked, "Trang tính 1", "Khi quý kết thúc")
	in.Set("confirm", firstMatch(t, confirmWith, asked))
	an.form(kr+"/source", in)
	lacksNone(t, "the source form", an.get(kr+"/source").Body.String(), `value="Trang tính 1!B2"`)
	set := func(query string) {
		t.Helper()
		if _, err := e.db.Exec(query); err != nil {
			t.Fatal(err)
		}
	}
	for state, want := range map[string]string{"cell_gone": "Ô này không còn", "column_gone": "Cột này không còn", "view_gone": "Dạng xem này không còn", "filter_gone": "bộ lọc", "too_large": "quá lớn", "slow": "đang giữ số đọc ngày"} {
		value := "NULL"
		if state == "slow" {
			value = "500"
		}
		set(`UPDATE goal_results SET state = '` + state + `', value = ` + value + ` WHERE bound = 1`)
		body := binh.get(path).Body.String()
		lacksNone(t, state, body, want)
		if strings.Contains(body, "Lương kín") || strings.Contains(body, "goals.state") {
			t.Errorf("%s: %s", state, body)
		}
	}
	if err := e.ps.Delete(context.Background(), an.user, page); err != nil {
		t.Fatal(err)
	}
	set(`UPDATE goals SET quarter = '2025-Q1'; UPDATE goal_results SET kept = 1, state = '', value = 500 WHERE bound = 1`)
	closed := binh.get(path).Body.String()
	lacksNone(t, "the closed goal", closed, "500", "Số giữ từ lúc quý kết thúc", "Đã đóng")
	lacksAll(t, "the closed goal", closed, "đã dừng", "/unbind", "/reopen", kr+"/source", "Lương kín")
	set(`UPDATE goal_results SET state = 'slow' WHERE bound = 1`)
	lacksNone(t, "closed on an older number", binh.get(path).Body.String(), "500", "Số giữ từ lúc quý kết thúc", "Mục tiêu đang giữ số đọc ngày")
	set(`UPDATE goal_results SET state = 'cell_gone', value = NULL WHERE bound = 1`)
	empty := binh.get(path).Body.String()
	lacksNone(t, "closed without a number", empty, "Quý kết thúc khi kết quả này không có số", "Ô này không còn")
	lacksAll(t, "closed without a number", empty, "Số giữ từ lúc", "gắn lại", "Đọc bằng quyền", "goals.")
	set(`UPDATE goal_results SET state = '', value = 500 WHERE bound = 1`)
	if w := an.form(kr+"/unbind", url.Values{}); w.Code != http.StatusBadRequest && w.Code != http.StatusSeeOther {
		t.Errorf("unbind = %d", w.Code)
	}
	lacksNone(t, "after trying to unbind", binh.get(path).Body.String(), "500")
	if w := binh.form(path+"/reopen", url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("the person in charge opens it: %d", w.Code)
	}
	lacksNone(t, "the author's screen", an.get(path).Body.String(), path+"/reopen", "24 giờ")
	if w := an.form(path+"/reopen", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatalf("reopen = %d %s", w.Code, w.Body)
	}
	open := binh.get(path).Body.String()
	lacksNone(t, "the open goal", open, "Đang mở lại", path+"/checkins", "500")
	lacksAll(t, "the open goal", open, kr+"/source", path+"/results/new")
	form := an.get(kr).Body.String()
	lacksNone(t, "the form of a reopened goal", form, "readonly", "Quý đã qua nên")
	lacksAll(t, "the form of a reopened goal", form, kr+"/delete")
	if w := an.form(path+"/results", goalValues(nil)); w.Code != http.StatusBadRequest {
		t.Errorf("a result is added = %d", w.Code)
	}
}

func TestAnOldResultFormDoesNotBringBackItsNumber(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	path := an.goal(t, goalValues(nil))
	kr := firstMatch(t, resultPath, an.get(path).Body.String())
	lacksNone(t, "the form", an.get(kr).Body.String(), `name="was" value="1.234,5"`)
	an.form(kr+"/value", url.Values{"value": {"1500"}})
	if w := an.form(kr, goalValues(url.Values{"value": {"1.234,5"}, "was": {"1.234,5"}, "result": {"Tên mới"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("saved = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "after the old form", an.get(path).Body.String(), "1.500", "Tên mới")
}

func TestTheAuditLogNamesTheWorkspacesOfAMovedGoal(t *testing.T) {
	e := newTestEnv(t)
	an, admin := e.login(t, "an@example.com"), e.login(t, "admin@example.com")
	ws, err := e.ps.CreateWorkspace(context.Background(), admin.user, "Kho lạnh")
	if err != nil {
		t.Fatal(err)
	}
	e.deps.Audit.Record(context.Background(), an.user.ID, "goal_edit", "", map[string]any{"id": "G", "from": ws.ID, "to": 0})
	lacksNone(t, "the audit log", admin.get("/admin/audit").Body.String(), "Từ: Kho lạnh", "Đến: Cả nhóm")
	h := pageHandlers{d: e.deps}
	rows, err := h.auditRows(httptest.NewRequest(http.MethodGet, "/", nil), an.user, audit.Filter{Action: "goal_edit"})
	if err != nil || len(rows) != 1 {
		t.Fatal(rows, err)
	}
	if got := strings.Join(rows[0].Facts, "|"); strings.Contains(got, "Kho lạnh") || !strings.Contains(got, fmt.Sprintf("Từ: không gian số %d", ws.ID)) {
		t.Errorf("somebody outside the workspace reads %q", got)
	}
}

func TestGoalNumbersAreTypedTheWayTheyAreShown(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@x.com")
	path := an.goal(t, goalValues(url.Values{"start": {"0.125"}, "target": {"3.500"}, "value": {"3,125"}}))
	body := an.get(path).Body.String()
	kr := firstMatch(t, resultPath, body)
	if !strings.Contains(body, `name="value" value="3,125"`) || !strings.Contains(body, "3.500 tr") {
		t.Fatalf("page = %s", body)
	}
	form := an.get(kr).Body.String()
	in := url.Values{"result": {"Doanh thu"}, "unit": {"tr"}}
	for _, name := range []string{"start", "target", "value", "was"} {
		in.Set(name, firstMatch(t, regexp.MustCompile(`name="`+name+`" value="([^"]*)"`), form))
	}
	if got := in.Get("start") + " " + in.Get("target") + " " + in.Get("value"); got != "0,125 3.500 3,125" {
		t.Errorf("the form shows %s", got)
	}
	if w := an.form(kr, in); w.Code != http.StatusSeeOther {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	if again := an.get(kr).Body.String(); firstMatch(t, regexp.MustCompile(`name="start" value="([^"]*)"`), again) != "0,125" || firstMatch(t, regexp.MustCompile(`name="target" value="([^"]*)"`), again) != "3.500" {
		t.Errorf("saving an unchanged form changed it: %s", again)
	}
	if w := an.form(kr+"/value", url.Values{"value": {"3.400"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("value = %d", w.Code)
	}
	if body := an.get(path).Body.String(); !strings.Contains(body, "3.400 tr") {
		t.Errorf("after 3.400: %s", body)
	}
}

func TestAGoalFormIsReadInTheLanguageItWasShownIn(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@x.com")
	path := an.goal(t, goalValues(url.Values{"lang": {"en"}, "target": {"3.500"}, "value": {"1.250"}}))
	if body := an.get(path).Body.String(); !strings.Contains(body, "3,5 tr") || !strings.Contains(body, `name="lang" value="vi"`) {
		t.Fatalf("page = %s", body)
	}
	kr := firstMatch(t, resultPath, an.get(path).Body.String())
	if w := an.form(kr+"/value", url.Values{"lang": {"en"}, "value": {"2.125"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("value = %d", w.Code)
	}
	if body := an.get(path).Body.String(); !strings.Contains(body, "2,125 tr") {
		t.Errorf("page = %s", body)
	}
	if form := an.get(kr).Body.String(); !strings.Contains(form, `name="lang" value="vi"`) {
		t.Errorf("form = %s", form)
	}
}
