package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
	"teampages/internal/timelog"
)

var (
	hourID  = regexp.MustCompile(`action="/hours/([A-Z0-9]+)/delete"`)
	clockID = regexp.MustCompile(`name="clock" value="([A-Z0-9]+)"`)
)

func enterStops(t *testing.T, what, body string) {
	t.Helper()
	_, rest, _ := strings.Cut(body, `aria-describedby="stop-hint"`)
	form, _, _ := strings.Cut(rest, "</form>")
	own := regexp.MustCompile(`<button[^>]*form="[^>]*>`).ReplaceAllString(form, "")
	first := regexp.MustCompile(`<button[^>]*>`).FindString(own)
	if first == "" || strings.Contains(first, "discard") {
		t.Errorf("%s: Enter presses %q", what, first)
	}
}

const secretNote = "bí mật & <b>riêng</b>"

func hourValues(card, hours, day, note string) url.Values {
	return url.Values{"card": {card}, "hours": {hours}, "day": {day}, "note": {note}}
}

func (e testEnv) share(t *testing.T, owner client, page string, role pages.Role, who ...client) {
	t.Helper()
	for _, c := range who {
		if err := e.ps.SetShare(context.Background(), owner.user, page, c.user.Email, role); err != nil {
			t.Fatal(err)
		}
	}
}

func noStore(t *testing.T, what string, h http.Header) {
	t.Helper()
	if got := h.Get("Cache-Control"); got != "no-store" {
		t.Errorf("%s: Cache-Control = %q", what, got)
	}
}

func TestHoursScreens(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	board := e.taskBoard(t, an, "Dự án <x>", `"title":"Việc <i>"`, `"title":"Khác"`)
	e.share(t, an, board, pages.RoleEdit, binh)
	today := time.Now().Format(dateLayout)
	add := "/a/" + board + "/hours"

	w := binh.form(add, hourValues("k0", "1,5", today, secretNote))
	if w.Code != http.StatusOK {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
	noStore(t, "the dialog", w.Header())
	lacksNone(t, "the dialog after adding", w.Body.String(), "Việc &lt;i&gt;", "bí mật &amp; &lt;b&gt;riêng&lt;/b&gt;", "1,5")
	bad := binh.form(add, hourValues("k0", "1.234", today, "nháp"))
	if bad.Code != http.StatusBadRequest {
		t.Errorf("three decimals = %d", bad.Code)
	}
	lacksNone(t, "the refused form", bad.Body.String(), `role="alert"`, `value="1.234"`, `value="nháp"`)
	for _, x := range []struct {
		card string
		want int
	}{{"none", http.StatusNotFound}, {"", http.StatusNotFound}} {
		if w := binh.form(add, hourValues(x.card, "1", today, "")); w.Code != x.want {
			t.Errorf("card %q = %d", x.card, w.Code)
		}
	}

	week := binh.get("/hours")
	noStore(t, "the week", week.Header())
	body := week.Body.String()
	lacksNone(t, "the week", body, "Việc &lt;i&gt;", "Dự án &lt;x&gt;", `href="/a/`+board+`#card=k0"`, "bí mật &amp;", "/help/time-log", `href="/hours/export.csv?week=`)
	id := hourID.FindStringSubmatch(body)
	if id == nil {
		t.Fatalf("no entry: %s", body)
	}
	lacksNone(t, "the form to change", binh.get("/hours?edit="+id[1]).Body.String(), `action="/hours/`+id[1]+`"`, `value="1.5"`, `value="`+today+`"`)
	change := binh.form("/hours/"+id[1], url.Values{"hours": {"2"}, "day": {"2026-01-05"}, "note": {"=1+1"}})
	if change.Code != http.StatusSeeOther || change.Header().Get("Location") != "/hours?week=2026-01-05" {
		t.Errorf("change = %d %s", change.Code, change.Header().Get("Location"))
	}
	refused := binh.form("/hours/"+id[1], url.Values{"hours": {"25"}, "day": {"2026-01-05"}, "note": {"x"}})
	if refused.Code != http.StatusBadRequest || !strings.Contains(refused.Body.String(), `value="25"`) {
		t.Errorf("too many hours = %d", refused.Code)
	}

	csv := binh.get("/hours/export.csv?week=2026-01-07")
	noStore(t, "the CSV", csv.Header())
	if got := csv.Body.String(); !strings.HasPrefix(got, "\ufeff") || !strings.Contains(got, "2026-01-05,Dự án <x>,Việc <i>,2,'=1+1") {
		t.Errorf("CSV = %q", got)
	}
	if got := an.get("/hours/export.csv?week=2026-01-07").Body.String(); strings.Contains(got, "1+1") || strings.Count(got, "\n") != 1 {
		t.Errorf("the owner's own CSV = %q", got)
	}

	owner := an.get(add + "?week=2026-01-05")
	noStore(t, "the board", owner.Header())
	lacksNone(t, "the board", owner.Body.String(), "binh@example.com", "=1&#43;1", "Việc &lt;i&gt;")
	lacksAll(t, "the board", owner.Body.String(), id[1])
	for _, x := range []struct {
		c    client
		path string
		want int
	}{{binh, add, http.StatusNotFound}, {an, "/a/none/hours", http.StatusNotFound}, {an, "/hours?edit=" + id[1], http.StatusNotFound}, {binh, "/hours?week=x", http.StatusBadRequest}, {binh, "/hours/export.csv?week=x", http.StatusBadRequest}} {
		if w := x.c.get(x.path); w.Code != x.want {
			t.Errorf("%s = %d, want %d", x.path, w.Code, x.want)
		}
	}
	for _, path := range []string{"/hours/" + id[1], "/hours/" + id[1] + "/delete"} {
		if w := an.form(path, url.Values{"hours": {"1"}, "day": {today}}); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "1+1") {
			t.Errorf("the owner posts %s: %d", path, w.Code)
		}
	}
	if w := binh.do(http.MethodPost, add, strings.NewReader(hourValues("k0", "1", today, "").Encode()), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("without csrf = %d", w.Code)
	}
	if w := binh.form("/hours/"+id[1]+"/delete", url.Values{"week": {"2026-01-05"}}); w.Code != http.StatusSeeOther || hourID.MatchString(binh.get("/hours?week=2026-01-05").Body.String()) {
		t.Errorf("delete = %d", w.Code)
	}
}

func TestHoursClockScreens(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	board := e.taskBoard(t, an, "Dự án", `"title":"Thẻ riêng"`, `"title":"Khác"`)
	e.share(t, an, board, pages.RoleEdit, binh)
	path := "/a/" + board + "/hours/clock"
	act := func(c client, act string, more ...string) (int, string) {
		v := url.Values{"act": {act}, "card": {"k0"}}
		for i := 0; i < len(more); i += 2 {
			v.Set(more[i], more[i+1])
		}
		w := c.form(path, v)
		return w.Code, w.Body.String()
	}
	code, body := act(binh, "start")
	id := clockID.FindStringSubmatch(body)
	if code != http.StatusOK || id == nil {
		t.Fatalf("start = %d %s", code, body)
	}
	if code, body = act(binh, "start", "card", "k1"); code != http.StatusBadRequest || !strings.Contains(body, "thẻ khác") {
		t.Errorf("a second clock = %d %s", code, body)
	}
	if code, body = act(binh, "stop", "clock", id[1]); code != http.StatusBadRequest || !strings.Contains(body, "15 phút") {
		t.Errorf("a clock of a moment = %d %s", code, body)
	}
	enterStops(t, "the dialog", body)
	enterStops(t, "the week", binh.get("/hours").Body.String())
	lacksAll(t, "a refusal", body, "dữ liệu không hợp lệ")
	lacksAll(t, "a clock of a moment", body, "quá 12 giờ")
	lacksNone(t, "a clock of a moment", body, `name="hours" value="" inputmode`)
	lacksNone(t, "the week with a clock", binh.get("/hours").Body.String(), `action="/hours/clock/stop"`, `action="/hours/clock/discard"`, id[1])
	lacksAll(t, "the owner's screens", an.get("/a/"+board+"/hours").Body.String()+an.get("/hours").Body.String()+an.get("/a/"+board+"/hours/card?card=k0").Body.String(), id[1], "clock/stop", "binh@example.com")
	if code, _ = act(an, "stop", "clock", id[1], "hours", "1"); code != http.StatusBadRequest {
		t.Errorf("the owner stops it = %d", code)
	}
	if _, err := e.db.Exec(`UPDATE time_clocks SET started_at = ?`, time.Now().Add(-13*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	lacksNone(t, "a long clock", binh.get("/hours").Body.String(), "Đồng hồ đã chạy quá 12 giờ")
	if w := binh.form("/hours/clock/stop", url.Values{"clock": {id[1]}}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "12 giờ") {
		t.Errorf("a long clock = %d", w.Code)
	}
	if err := e.ps.Delete(context.Background(), an.user, board); err != nil {
		t.Fatal(err)
	}
	body = binh.get("/hours").Body.String()
	lacksNone(t, "a clock on a lost page", body, id[1])
	lacksAll(t, "a clock on a lost page", body, "Dự án", "Thẻ riêng", board)
	if code, body = act(binh, "stop", "clock", id[1], "hours", "3"); code != http.StatusOK || !strings.Contains(body, `href="/hours"`) || strings.Contains(body, "Dự án") {
		t.Errorf("stop from an old tab = %d %s", code, body)
	}
	lacksNone(t, "the kept hours", binh.get("/hours?week="+time.Now().Add(-13*time.Hour).Format(dateLayout)).Body.String(), `action="/hours/`+id[1]+`/delete"`)
}

func TestNobodyElseNoticesHours(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh, chi, admin := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com"), e.login(t, testCfg.AdminEmail)
	board := e.taskBoard(t, an, "Dự án", fmt.Sprintf(`"title":"Việc","due":"2020-01-01","estimate":2,"assignees":[%d]`, an.user.ID))
	e.share(t, an, board, pages.RoleEdit, binh, chi, admin)
	csrf := regexp.MustCompile(`frame-url[^"]*|https?://[^"]*|\?t=[^"]*`)
	screens := func(c client) map[string]string {
		out := map[string]string{}
		for _, path := range []string{"/", "/activity", "/my-work", "/workload", "/calendar", "/hours", "/a/" + board, "/a/" + board + "/hours", "/a/" + board + "/hours/card?card=k0", "/a/" + board + "/history", "/a/" + board + "/versions", "/admin/audit", "/admin/status", "/admin/storage"} {
			w := c.get(path)
			out[path] = fmt.Sprint(w.Code) + csrf.ReplaceAllString(w.Body.String(), "")
		}
		return out
	}
	for _, c := range []client{chi, admin} {
		screens(c)
	}
	before := map[string]map[string]string{"chi": screens(chi), "admin": screens(admin)}
	if _, err := e.deps.Hours.Add(ctx, binh.user, timelog.Input{Page: board, Card: "k0", Hours: 7.77, Note: "bí mật"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.deps.Hours.Start(ctx, binh.user, board, "k0"); err != nil {
		t.Fatal(err)
	}
	for name, after := range map[string]map[string]string{"chi": screens(chi), "admin": screens(admin)} {
		for path, body := range after {
			if body != before[name][path] {
				t.Errorf("%s notices it on %s", name, path)
			}
		}
	}
	lacksNone(t, "the owner's workload", an.get("/workload").Body.String(), "7,77")
	lacksNone(t, "the own workload", binh.get("/workload").Body.String(), "7,77")
	var audits int
	if err := e.db.QueryRow(`SELECT count(*) FROM audit_log WHERE action LIKE '%hour%' OR action LIKE '%clock%' OR details LIKE '%mật%' OR details LIKE '%7.77%'`).Scan(&audits); err != nil || audits != 0 {
		t.Errorf("audit = %d %v", audits, err)
	}
	if got := fmt.Sprint(an.get("/a/"+board+"/history").Body, an.get("/a/"+board+"/audit").Body); strings.Contains(got, "bí mật") || strings.Contains(got, "7,77") {
		t.Error("the history or the page activity tells")
	}
}

func TestTheBoardOffersHoursToWhoMayLog(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh, chi := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com")
	board := e.taskBoard(t, an, "Dự án", `"title":"Việc"`)
	e.share(t, an, board, pages.RoleEdit, binh)
	e.share(t, an, board, pages.RoleView, chi)
	if err := e.ps.Lock(ctx, an.user, board); err != nil {
		t.Fatal(err)
	}
	view := "/a/" + board
	lacksNone(t, "the owner's board", an.get(view).Body.String(), `data-hours="/a/`+board+`/hours/card"`, `data-hours-edit`, `href="/a/`+board+`/hours"`, `id="hours"`, "/static/hours.js")
	lacksNone(t, "an editor's locked board", binh.get(view).Body.String(), `data-hours="`, `data-hours-edit`)
	lacksAll(t, "an editor's board", binh.get(view).Body.String(), `href="/a/`+board+`/hours"`)
	lacksNone(t, "a viewer's board", chi.get(view).Body.String(), `data-hours="`)
	lacksAll(t, "a viewer's board", chi.get(view).Body.String(), `data-hours-edit`)
	if w := chi.get(view + "/hours/card?card=k0"); w.Code != http.StatusForbidden {
		t.Errorf("a viewer who is not assigned = %d", w.Code)
	}
	if w := binh.form(view+"/hours", hourValues("k0", "1", "", "")); w.Code != http.StatusOK {
		t.Errorf("a locked page = %d %s", w.Code, w.Body)
	}
	if err := e.ps.InviteGuest(ctx, an.user, board, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	g := e.loginGuest(t, "guest@out.test")
	lacksAll(t, "a guest's board", g.get(view).Body.String(), "data-hours", "/static/hours.js", `id="hours"`)
	for _, path := range []string{"/hours", "/hours/export.csv", view + "/hours", view + "/hours/card?card=k0"} {
		if w := g.get(path); w.Code != http.StatusNotFound {
			t.Errorf("a guest opens %s: %d", path, w.Code)
		}
	}
	lacksAll(t, "another kind of page", an.get("/a/"+e.docPage(t, an, "").ID).Body.String(), "data-hours", "/static/hours.js")
}

func TestHandoverTellsWhoSeesTheHours(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	board := e.taskBoard(t, an, "Dự án", `"title":"Việc"`)
	w := an.form("/handover", url.Values{"page": {board}, "email": {binh.user.Email}, "keep": {"edit"}})
	lacksNone(t, "the check before a handover", w.Body.String(), "giờ mọi người đã ghi", "kể cả giờ và ghi chú cũ")
	lacksAll(t, "the check before a handover", w.Body.String(), "từ lúc chuyển")
	other := an.create("Trang thường")
	w = an.form("/handover", url.Values{"page": {other.ID}, "email": {binh.user.Email}, "keep": {"edit"}})
	lacksAll(t, "a handover without a task board", w.Body.String(), "giờ mọi người đã ghi", "từ lúc chuyển")

	admin := e.login(t, testCfg.AdminEmail)
	w = admin.form("/admin/handover", url.Values{"user": {fmt.Sprint(an.user.ID)}, "email": {admin.user.Email}, "keep": {"edit"}})
	lacksNone(t, "the check of an administrator", w.Body.String(), "từ lúc chuyển", "Giờ và ghi chú cũ")
	lacksAll(t, "the check of an administrator", w.Body.String(), "giờ mọi người đã ghi")
	e.taskBoard(t, admin, "Của quản trị", `"title":"Việc"`)
	w = admin.form("/admin/handover", url.Values{"user": {fmt.Sprint(admin.user.ID)}, "email": {binh.user.Email}, "keep": {"edit"}})
	lacksNone(t, "an administrator gives away their own pages", w.Body.String(), "giờ mọi người đã ghi")
}

func TestHoursOfADayAndOfASecondStopAreRefusedInTheForm(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	board := e.taskBoard(t, an, "Dự án", `"title":"Việc"`)
	const day = "2026-01-05"
	add, path := "/a/"+board+"/hours", "/a/"+board+"/hours/clock"
	if w := an.form(add, hourValues("k0", "20", day, "")); w.Code != http.StatusOK {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
	w := an.form(add, hourValues("k0", "5", day, "nháp"))
	if w.Code != http.StatusBadRequest {
		t.Errorf("25 hours in a day = %d", w.Code)
	}
	lacksNone(t, "25 hours in a day", w.Body.String(), "một ngày có tối đa 24 giờ", "đã có 20 giờ", `value="nháp"`)

	id := clockID.FindStringSubmatch(an.form(path, url.Values{"act": {"start"}, "card": {"k0"}}).Body.String())
	if id == nil {
		t.Fatal("no clock")
	}
	stop := func(hours, note string) url.Values {
		return url.Values{"act": {"stop"}, "card": {"k0"}, "clock": {id[1]}, "hours": {hours}, "note": {note}}
	}
	if w := an.form(path, stop("2", "một")); w.Code != http.StatusOK {
		t.Fatalf("stop = %d %s", w.Code, w.Body)
	}
	if w := an.form(path, stop("2", "một")); w.Code != http.StatusOK {
		t.Errorf("the same stop again = %d", w.Code)
	}
	an.form(path, url.Values{"act": {"start"}, "card": {"k0"}})
	for where, to := range map[string]string{"the dialog": path, "the week": "/hours/clock/stop"} {
		w := an.form(to, stop("7", "hai"))
		if w.Code != http.StatusConflict {
			t.Errorf("%s: a second stop = %d", where, w.Code)
		}
		lacksNone(t, where, w.Body.String(), `role="alert"`, "đã dừng trước đó và đã ghi 2 giờ", "“một”", `name="hours" value="" inputmode`)
		lacksAll(t, where, w.Body.String(), "hai\"", "dữ liệu không hợp lệ")
	}
	noStore(t, "the workload", an.get("/workload").Header())
}
