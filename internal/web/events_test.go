package web

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func eventValues(day string, more url.Values) url.Values {
	v := url.Values{"title": {"Họp <b>đội</b>"}, "when": {"time"}, "start": {day + "T09:00"}, "end": {day + "T10:00"}, "zone": {"Asia/Ho_Chi_Minh"}, "repeat": {""}, "remind": {"60"}}
	for k, s := range more {
		v[k] = s
	}
	return v
}

func (c client) event(t *testing.T, in url.Values) string {
	t.Helper()
	w := c.form("/calendar/events", in)
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/calendar/events/") {
		t.Fatalf("add = %d %q %s", w.Code, to, w.Body)
	}
	return strings.TrimPrefix(strings.Split(to, "?")[0], "/calendar/events/")
}

func lacksNone(t *testing.T, what, body string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(body, s) {
			t.Errorf("%s lacks %q", what, s)
		}
	}
}

func idOf(c client) string { return strconv.FormatInt(c.user.ID, 10) }

func TestEventScreens(t *testing.T) {
	e := newTestEnv(t)
	an, binh, chi := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com")
	start := time.Now().UTC().AddDate(0, 0, 7)
	day, next := start.Format(dateLayout), start.AddDate(0, 0, 7).Format(dateLayout)
	eid := an.event(t, eventValues(day, url.Values{"private": {"1"}, "place": {"https://meet.example.test/a?b=1&c=2"}, "note": {"Mang <i>laptop</i>"}, "people": {idOf(binh)}, "repeat": {"weekly"}, "ends": {"times"}, "times": {"3"}}))
	path := "/calendar/events/" + eid
	lacksNone(t, "the author's screen", an.get(path+"?day="+day).Body.String(), "Họp &lt;b&gt;đội&lt;/b&gt;", `href="https://meet.example.test/a?b=1&amp;c=2" class="inline-link" target="_blank" rel="noopener noreferrer"`,
		"Mang &lt;i&gt;laptop&lt;/i&gt;", "Hằng tuần", "3 lần", path+"/edit?day="+day+"&amp;scope=one", "Riêng tư", "1 giờ")
	body := binh.get(path + "?day=" + day).Body.String()
	lacksNone(t, "the invited person's screen", body, path+"/answer", "Chưa trả lời")
	if strings.Contains(body, "/edit?") || strings.Contains(body, path+"/cancel") {
		t.Error("an invited person is offered to change the event")
	}
	if w := binh.form(path+"/answer", url.Values{"day": {next}, "answer": {"yes"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != path+"?day="+next {
		t.Errorf("answer = %d %s", w.Code, w.Header().Get("Location"))
	}
	for _, get := range []string{path, path + "/edit"} {
		hidden, none := chi.get(get), chi.get(strings.Replace(get, eid, "NOPE", 1))
		if hidden.Code != http.StatusNotFound || none.Code != hidden.Code || strings.Contains(hidden.Body.String(), "Họp") {
			t.Errorf("GET %s = %d, none = %d", get, hidden.Code, none.Code)
		}
	}
	if w := binh.get(path + "/edit?day=" + day); w.Code != http.StatusForbidden {
		t.Errorf("an invited person opens the form: %d", w.Code)
	}
	month := "/calendar?date=" + day
	lacksNone(t, "the calendar", binh.get(month).Body.String(), path+"?day="+day, "/calendar/events/new?date="+day)
	if body := chi.get(month).Body.String(); strings.Contains(body, eid) || strings.Contains(body, "Họp") {
		t.Error("the calendar shows a private event to someone else")
	}
	lacksNone(t, "the English screen", an.do(http.MethodGet, path+"?day="+day, nil, "", false, "Accept-Language", "en").Body.String(), eid)
}

func TestChangingAnEventInTheForm(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	start := time.Now().UTC().AddDate(0, 0, 7)
	at := func(n int) string { return start.AddDate(0, 0, n).Format(dateLayout) }
	eid := an.event(t, eventValues(at(0), url.Values{"people": {idOf(binh)}, "repeat": {"weekly"}, "ends": {"times"}, "times": {"4"}}))
	path := "/calendar/events/" + eid
	one := an.get(path + "/edit?scope=one&day=" + at(7)).Body.String()
	lacksNone(t, "the form for one", one, `name="start" value="`+at(7)+`T09:00"`)
	if strings.Contains(one, `name="repeat"`) || strings.Contains(one, `name="start_day"`) {
		t.Error("the form for one occurrence offers more than its time")
	}
	w := an.form(path, url.Values{"day": {at(7)}, "scope": {"one"}, "version": {"1"}, "title": {"x"}, "when": {"time"}, "zone": {"Asia/Ho_Chi_Minh"}, "start": {at(8) + "T15:00"}, "end": {at(8) + "T16:00"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("move = %d %s", w.Code, w.Body)
	}
	rest := an.get(path + "/edit?scope=following&day=" + at(7)).Body.String()
	lacksNone(t, "the form for the rest", rest, `name="start" value="`+at(7)+`T09:00"`, `name="times" value="3"`, `value="`+idOf(binh)+`" checked`)
	in := eventValues(at(7), url.Values{"day": {at(7)}, "scope": {"following"}, "version": {"1"}, "title": {"Tên mới"}, "repeat": {"weekly"}, "on": {strings.ToLower(start.Format("Mon"))}, "ends": {"times"}, "times": {"3"}, "people": {idOf(binh)}})
	stale := an.form(path, in)
	if stale.Code != http.StatusConflict {
		t.Fatalf("an old form = %d", stale.Code)
	}
	lacksNone(t, "the refused form", stale.Body.String(), `value="Tên mới"`, `name="version" value="2"`, "chưa được lưu")
	in.Set("version", "2")
	w = an.form(path, in)
	if w.Code != http.StatusSeeOther || strings.Contains(w.Header().Get("Location"), eid) {
		t.Fatalf("the rest = %d %s %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	in = eventValues(at(0), url.Values{"title": {""}, "note": {"giữ lại"}})
	if w := an.form("/calendar/events", in); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "giữ lại") || !strings.Contains(w.Body.String(), "tên sự kiện phải") {
		t.Errorf("no title = %d", w.Code)
	}
	if w := an.form(path+"/cancel", url.Values{"day": {at(0)}, "scope": {"following"}, "version": {"3"}}); w.Code != http.StatusSeeOther {
		t.Errorf("cancel = %d %s", w.Code, w.Body)
	}
	if w := an.get(path); w.Code != http.StatusNotFound {
		t.Errorf("after cancelling = %d", w.Code)
	}
}

func TestAnAdministratorWhoIsInvitedStaysInvitedAfterEditing(t *testing.T) {
	e := newTestEnv(t)
	boss, an := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com")
	day := time.Now().UTC().AddDate(0, 0, 7).Format(dateLayout)
	eid := an.event(t, eventValues(day, url.Values{"people": {idOf(boss)}}))
	if w := boss.form("/calendar/events/"+eid, eventValues(day, url.Values{"day": {day}, "version": {"1"}, "people": {idOf(an)}, "note": {"x"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("change = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "the screen", boss.get("/calendar/events/"+eid).Body.String(), "/calendar/events/"+eid+"/answer")
}

func TestGuestsSeeNoEvents(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	day := time.Now().UTC().AddDate(0, 0, 7).Format(dateLayout)
	eid := an.event(t, eventValues(day, nil))
	p, err := e.ps.Create(context.Background(), an.user, "Trang", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err != nil {
		t.Fatal(err)
	}
	check(t, e.ps.InviteGuest(context.Background(), an.user, p.ID, "guest@out.test", "view", time.Now().Add(time.Hour)))
	guest := e.loginGuest(t, "guest@out.test")
	w := guest.get("/calendar?date=" + day)
	if body := w.Body.String(); w.Code != http.StatusOK || strings.Contains(body, eid) || strings.Contains(body, "Sự kiện") || strings.Contains(body, "/calendar/events") {
		t.Errorf("a guest's calendar = %d, events in it: %v", w.Code, strings.Contains(body, "Sự kiện"))
	}
	for _, path := range []string{"/calendar/events/new", "/calendar/events/" + eid} {
		if w := guest.get(path); w.Code != http.StatusNotFound {
			t.Errorf("a guest opens %s: %d", path, w.Code)
		}
	}
	if w := guest.form("/calendar/events", eventValues(day, nil)); w.Code != http.StatusNotFound {
		t.Errorf("a guest adds an event: %d", w.Code)
	}
}

func TestALinkToACancelledDayOpensTheEvent(t *testing.T) {
	e := newTestEnv(t)
	an, chi := e.login(t, "an@example.com"), e.login(t, "chi@example.com")
	start := time.Now().UTC().AddDate(0, 0, 7)
	day, next := start.Format(dateLayout), start.AddDate(0, 0, 7).Format(dateLayout)
	eid := an.event(t, eventValues(day, url.Values{"private": {"1"}, "repeat": {"weekly"}, "ends": {"times"}, "times": {"3"}}))
	path := "/calendar/events/" + eid
	if w := an.form(path+"/cancel", url.Values{"day": {day}, "scope": {"one"}, "version": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatalf("cancel = %d", w.Code)
	}
	w := an.get(path + "?day=" + day)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "/edit?day="+next) {
		t.Errorf("an old link = %d", w.Code)
	}
	if w := chi.get(path + "?day=" + day); w.Code != http.StatusNotFound {
		t.Errorf("someone else = %d", w.Code)
	}
}
