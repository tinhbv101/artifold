package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/timeoff"
)

func offValues(from, to, part string, more ...string) url.Values {
	v := url.Values{"from": {from}, "to": {to}, "part": {part}}
	for i := 0; i < len(more); i += 2 {
		v.Set(more[i], more[i+1])
	}
	return v
}

func (c client) off(t *testing.T, v url.Values) {
	t.Helper()
	if w := c.form("/time-off", v); w.Code != http.StatusSeeOther {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
}

func lacksAll(t *testing.T, what, body string, unwanted ...string) {
	t.Helper()
	for _, s := range unwanted {
		if strings.Contains(body, s) {
			t.Errorf("%s has %q", what, s)
		}
	}
}

var offID = regexp.MustCompile(`action="/time-off/(\d+)/delete"`)

func TestTimeOffScreen(t *testing.T) {
	e := newTestEnv(t)
	boss, an, binh := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	an.off(t, offValues("2090-01-02", "2090-01-04", "whole"))
	an.off(t, offValues("2020-01-02", "2020-01-02", "morning"))
	body := an.get("/time-off").Body.String()
	lacksNone(t, "own days", body, "02/01/2090 – 04/01/2090", "02/01/2020", "Buổi sáng", `/help/time-off`, `name="part"`, `href="/calendar?kind=away"`, "lý do")
	lacksAll(t, "a member's screen", body, `action="/time-off/holidays"`, `name="person"`, `name="reason"`, `name="note"`)
	ids := offID.FindAllStringSubmatch(body, -1)
	if len(ids) != 2 {
		t.Fatalf("entries = %v", ids)
	}
	id := ids[0][1]
	lacksNone(t, "the form to change", an.get("/time-off?edit="+id).Body.String(), `action="/time-off/`+id+`"`, `name="from" value="2090-01-02"`, `name="to" value="2090-01-04"`)
	lacksAll(t, "someone else's screen", binh.get("/time-off").Body.String(), "2090")
	for _, path := range []string{"/time-off?edit=" + id, "/time-off?person=" + idOf(an)} {
		if w := binh.get(path); w.Code != http.StatusForbidden {
			t.Errorf("another member opens %s: %d", path, w.Code)
		}
	}
	for path, v := range map[string]url.Values{"/time-off/" + id: offValues("2090-01-02", "2090-01-02", "whole"), "/time-off/" + id + "/delete": {}, "/time-off": offValues("2090-01-02", "2090-01-02", "whole", "person", idOf(an))} {
		if w := binh.form(path, v); w.Code != http.StatusForbidden {
			t.Errorf("another member posts %s: %d", path, w.Code)
		}
	}
	bad := an.form("/time-off", offValues("2090-02-05", "2090-02-01", "afternoon"))
	if bad.Code != http.StatusBadRequest {
		t.Errorf("a last day before the first = %d", bad.Code)
	}
	lacksNone(t, "the refused form", bad.Body.String(), `role="alert"`, `value="2090-02-05"`, `value="2090-02-01"`, `value="afternoon" selected`)

	theirs := "/time-off?person=" + idOf(an)
	lacksNone(t, "the administrator's screen", boss.get(theirs).Body.String(), "02/01/2090 – 04/01/2090", `name="person" value="`+idOf(an)+`"`, `action="/time-off/holidays"`, "nhận thông báo")
	if w := boss.form("/time-off/"+id, offValues("2090-01-02", "2090-01-03", "whole")); w.Code != http.StatusSeeOther || w.Header().Get("Location") != theirs {
		t.Errorf("the administrator changes = %d %s", w.Code, w.Header().Get("Location"))
	}
	lacksNone(t, "the person's notices", an.get("/activity").Body.String(), "đã sửa ngày vắng của bạn", `href="/time-off"`)
	log := boss.get("/admin/audit?action=time_off_edit").Body.String()
	lacksNone(t, "the audit log", log, "an@example.com", "Đổi ngày vắng của người khác")
	lacksAll(t, "the audit log", log, "2090")
	an.form("/time-off/"+id, offValues("2090-01-02", "", "whole"))
	lacksAll(t, "days changed to one by clearing the last", an.get("/time-off").Body.String(), "03/01/2090")
	if w := an.form("/time-off/"+id+"/delete", url.Values{}); w.Code != http.StatusSeeOther || strings.Contains(an.get("/time-off").Body.String(), "2090") {
		t.Errorf("delete = %d", w.Code)
	}
	if w := an.form("/time-off/"+id+"/delete", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("deleted twice = %d", w.Code)
	}
	if _, err := e.db.Exec(`UPDATE users SET lang = 'en' WHERE id = ?`, an.user.ID); err != nil {
		t.Fatal(err)
	}
	lacksNone(t, "the English screen", an.get("/time-off").Body.String(), "Time off", "Morning")
}

func TestTheAdministratorTidiesUpAfterSomeoneWhoLeft(t *testing.T) {
	e := newTestEnv(t)
	boss, an, binh := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	an.off(t, offValues("2090-01-02", "2090-01-04", "whole"))
	id := offID.FindStringSubmatch(an.get("/time-off").Body.String())[1]
	check(t, e.store.RemoveAllowed(context.Background(), an.user.Email))
	theirs := "/time-off?person=" + idOf(an)
	lacksNone(t, "the choice of people", boss.get("/time-off").Body.String(), `<option value="`+idOf(an)+`"`, "đã rời đội")
	screen := boss.get(theirs).Body.String()
	lacksNone(t, "the days left", screen, "02/01/2090 – 04/01/2090", "không nhận thông báo")
	lacksAll(t, "the days left", screen, `aria-labelledby="off-form"`, "họ nhận thông báo")
	lacksNone(t, "the form to change", boss.get("/time-off?edit="+id).Body.String(), `aria-labelledby="off-form"`, `value="2090-01-04"`)
	if w := binh.get(theirs); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "2090") {
		t.Errorf("a member opens %d", w.Code)
	}
	for who, c := range map[string]client{"a member": binh, "the administrator": boss} {
		lacksAll(t, "the calendar of "+who, c.get("/calendar?date=2090-01-02&kind=away").Body.String(), "an@example.com")
	}
	if w := boss.form("/time-off/"+id, offValues("2090-01-02", "2090-01-03", "whole")); w.Code != http.StatusSeeOther || w.Header().Get("Location") != theirs {
		t.Errorf("change = %d %s", w.Code, w.Header().Get("Location"))
	}
	if w := boss.form("/time-off/"+id+"/delete", url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/time-off" {
		t.Errorf("delete the last = %d %s", w.Code, w.Header().Get("Location"))
	}
	lacksAll(t, "the choice afterwards", boss.get("/time-off").Body.String(), `<option value="`+idOf(an)+`"`)
}

func TestHolidaysOnTheTimeOffScreen(t *testing.T) {
	e := newTestEnv(t)
	boss, an := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com")
	in := url.Values{"from": {"2090-04-30"}, "to": {"2090-05-01"}, "name": {"Lễ <b>"}}
	if w := an.form("/time-off/holidays", in); w.Code != http.StatusForbidden {
		t.Errorf("a member adds a holiday: %d", w.Code)
	}
	if w := boss.form("/time-off/holidays", in); w.Code != http.StatusSeeOther {
		t.Fatalf("add = %d %s", w.Code, w.Body)
	}
	body := an.get("/time-off").Body.String()
	lacksNone(t, "a member's list", body, "Lễ &lt;b&gt;", "30/04/2090 – 01/05/2090")
	lacksAll(t, "a member's list", body, "/time-off/holidays/")
	lacksNone(t, "the calendar", an.get("/calendar?date=2090-05-01&kind=away").Body.String(), "Nghỉ: Lễ &lt;b&gt;")
	if w := boss.form("/time-off/holidays", url.Values{"from": {"2090-04-30"}, "to": {"2090-05-01"}, "name": {""}}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `role="alert"`) {
		t.Errorf("no name = %d", w.Code)
	}
	del := regexp.MustCompile(`/time-off/holidays/\d+/delete`).FindString(boss.get("/time-off").Body.String())
	if w := an.form(del, url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("a member deletes %q: %d", del, w.Code)
	}
	if w := boss.form(del, url.Values{}); w.Code != http.StatusSeeOther || strings.Contains(an.get("/time-off").Body.String(), "2090") {
		t.Errorf("delete = %d", w.Code)
	}
}

func TestTheCalendarShowsWhoIsAway(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	an.off(t, offValues("2090-01-30", "2090-02-02", "afternoon"))
	for i := range 4 {
		binh.event(t, eventValues("2090-01-31", url.Values{"title": {fmt.Sprint("Họp ", i)}}))
	}
	body := binh.get("/calendar?date=2090-02-01").Body.String()
	if n := strings.Count(body, "an@example.com vắng buổi chiều"); n != 3 {
		t.Errorf("days shown = %d, want 3", n)
	}
	lacksNone(t, "the filter", body, `value="away"`)
	if day := binh.get("/calendar?date=2090-01-31&day=2090-01-31").Body.String(); strings.Index(day, "Họp 3") > strings.LastIndex(day, "vắng buổi chiều") {
		t.Error("someone away comes before an event")
	}
	lacksAll(t, "only mine", binh.get("/calendar?date=2090-02-01&mine=1").Body.String(), "vắng buổi chiều")
	lacksNone(t, "own days", an.get("/calendar?date=2090-02-01&mine=1").Body.String(), "vắng buổi chiều", `href="/time-off"`)
}

type awayAnswer struct {
	Today string                  `json:"today"`
	Days  map[string]timeoff.Days `json:"days"`
}

func TestTheCardPickerLearnsWhoIsAwayFromMembersOnly(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh, chi, dung := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com"), e.login(t, "dung@example.com")
	soon := time.Now().AddDate(0, 0, 20).Format(dateLayout)
	for _, c := range []client{binh, chi} {
		c.off(t, offValues(soon, soon, "morning"))
	}
	board, document := e.taskBoard(t, an, "Bảng"), e.docPage(t, an, "").ID
	custom := e.docPage(t, an, "<script>fetch('/')</script>").ID
	for _, id := range []string{board, document, custom} {
		check(t, e.ps.SetShare(ctx, an.user, id, binh.user.Email, pages.RoleEdit))
		check(t, e.ps.SetShare(ctx, an.user, id, dung.user.Email, pages.RoleView))
		check(t, e.ps.InviteGuest(ctx, an.user, id, "guest@out.test", "edit", time.Now().Add(time.Hour)))
	}
	guest := e.loginGuest(t, "guest@out.test")
	for _, id := range []string{board, document} {
		path := "/a/" + id + "/away"
		lacksNone(t, "the page", an.get("/a/"+id).Body.String(), `data-away="`+path+`"`)
		w := an.get(path)
		var out awayAnswer
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("away = %d %s %v", w.Code, w.Body, err)
		}
		if len(out.Days) != 1 || out.Days[idOf(binh)][soon] != timeoff.Morning {
			t.Errorf("away = %s", w.Body)
		}
		for name, c := range map[string]client{"a guest": guest, "a reader": dung, "someone without the page": chi} {
			if w := c.get(path); w.Code != http.StatusNotFound {
				t.Errorf("%s reads who is away: %d %s", name, w.Code, w.Body)
			}
		}
		lacksAll(t, "a guest's page", guest.get("/a/"+id).Body.String(), "data-away", soon)
		lacksAll(t, "a reader's page", dung.get("/a/"+id).Body.String(), "data-away")
	}
	lacksAll(t, "a page with its own script", an.get("/a/"+custom).Body.String(), "data-away")
	if w := an.get("/a/" + custom + "/away"); w.Code != http.StatusNotFound {
		t.Errorf("a page with its own script = %d", w.Code)
	}
}

func TestTheCardPickerCountsFromTheDayOfTheTeam(t *testing.T) {
	e := newTestEnv(t)
	now := time.Date(2091, 1, 1, 0, 5, 0, 0, time.FixedZone("ICT", 7*3600))
	e.deps.TimeOff = timeoff.New(timeoff.Deps{DB: e.db, AdminEmail: e.store.AdminEmail(), Now: func() time.Time { return now }, Notify: e.notes, Audit: e.deps.Audit.Record, Push: func([]notify.Note) {}})
	e.srv = NewServer(e.deps)
	an := e.login(t, "an@example.com")
	an.off(t, offValues("2090-12-31", "2091-01-01", "whole"))
	var out awayAnswer
	w := an.get("/a/" + e.taskBoard(t, an, "Bảng") + "/away")
	check(t, json.Unmarshal(w.Body.Bytes(), &out))
	if out.Today != "2091-01-01" || len(out.Days[idOf(an)]) != 1 || out.Days[idOf(an)]["2091-01-01"] != timeoff.Whole {
		t.Errorf("just after midnight = %s", w.Body)
	}
}

func TestTheEventFormLearnsWhoIsAway(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	binh.off(t, offValues("2090-01-04", "2090-01-04", "morning"))
	binh.off(t, offValues("2090-01-09", "2090-01-10", "whole"))
	ask := func(c client, v url.Values) string {
		t.Helper()
		w := c.get("/time-off/away?" + v.Encode())
		if w.Code != http.StatusOK {
			t.Fatalf("away = %d %s", w.Code, w.Body)
		}
		var out map[string]string
		check(t, json.Unmarshal(w.Body.Bytes(), &out))
		if len(out) > 1 {
			t.Errorf("away = %v", out)
		}
		return out[idOf(binh)]
	}
	local := func(hour int) string {
		return time.Date(2090, 1, 4, hour, 0, 0, 0, time.Now().Location()).UTC().Format("2006-01-02T15:04")
	}
	timed := func(from, to int) url.Values {
		return url.Values{"when": {"time"}, "start": {local(from)}, "end": {local(to)}, "zone": {"UTC"}}
	}
	days := func(from, to string) url.Values {
		return url.Values{"when": {"days"}, "start_day": {from}, "end_day": {to}, "zone": {"UTC"}}
	}
	for name, x := range map[string]struct {
		in   url.Values
		want string
	}{
		"in the morning":      {timed(9, 10), "Vắng buổi sáng 04/01/2090"},
		"in the afternoon":    {timed(13, 14), ""},
		"the whole day":       {days("2090-01-04", "2090-01-04"), "Vắng buổi sáng 04/01/2090"},
		"part of the days":    {days("2090-01-08", "2090-01-10"), "Vắng 2 ngày trong thời gian này"},
		"all of the days":     {days("2090-01-09", "2090-01-10"), "Vắng 2 ngày trong thời gian này"},
		"one of several":      {days("2090-01-10", "2090-01-12"), "Vắng ngày 10/01/2090"},
		"not away":            {days("2090-01-05", "2090-01-06"), ""},
		"half typed":          {url.Values{"when": {"time"}, "start": {"2090-01"}, "zone": {"UTC"}}, ""},
		"an unknown zone":     {url.Values{"when": {"time"}, "start": {local(9)}, "end": {local(10)}, "zone": {"x"}}, ""},
		"the end before":      {timed(10, 9), ""},
		"far too many days":   {days("2090-01-01", "2099-01-01"), ""},
		"the last day before": {days("2090-01-05", "2090-01-04"), ""},
	} {
		if got := ask(an, x.in); got != x.want {
			t.Errorf("%s = %q, want %q", name, got, x.want)
		}
	}
	lacksNone(t, "the event form", an.get("/calendar/events/new").Body.String(), "/static/time-off.js")
	p, err := e.ps.Create(context.Background(), an.user, "Trang", []pages.File{{Path: "index.html", Data: []byte("x")}})
	check(t, err)
	check(t, e.ps.InviteGuest(context.Background(), an.user, p.ID, "guest@out.test", "view", time.Now().Add(time.Hour)))
	guest := e.loginGuest(t, "guest@out.test")
	for _, path := range []string{"/time-off", "/time-off/away?" + days("2090-01-04", "2090-01-04").Encode()} {
		if w := guest.get(path); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "binh") {
			t.Errorf("a guest opens %s: %d", path, w.Code)
		}
	}
	if w := guest.form("/time-off", offValues("2090-01-04", "2090-01-04", "whole")); w.Code != http.StatusNotFound {
		t.Errorf("a guest adds days: %d", w.Code)
	}
	lacksAll(t, "a guest's calendar", guest.get("/calendar?date=2090-01-04&kind=away").Body.String(), "binh", "vắng", `value="away"`)
}

func TestWorkloadShowsTheLoweredLimit(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	e.taskBoard(t, an, "Dự án", fmt.Sprintf(`"title":"Việc","due":"2020-01-01","estimate":38,"assignees":[%d]`, an.user.ID))
	lacksAll(t, "without days away", an.get("/workload").Body.String(), "vì vắng")
	now := time.Now()
	monday := now.AddDate(0, 0, -(int(now.Weekday())+6)%7).Format(dateLayout)
	an.off(t, offValues(monday, monday, "morning"))
	body := an.get("/workload").Body.String()
	lacksNone(t, "with half a day away", body, "còn 36 giờ vì vắng", "quá 2")
	if n := strings.Count(body, "còn 36 giờ vì vắng"); n != 2 {
		t.Errorf("shown %d times, want once and once for screen readers", n)
	}
}
