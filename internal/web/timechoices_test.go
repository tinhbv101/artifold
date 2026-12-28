package web

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/teamevents"
)

func timesValues(day string, more url.Values) url.Values {
	v := url.Values{"title": {"Họp <b>quý</b>"}, "minutes": {"60"}, "zone": {"Asia/Ho_Chi_Minh"}, "starts": {day + "T09:00", "", day + "T14:00", ""}}
	for k, s := range more {
		v[k] = s
	}
	return v
}

func (c client) askTimes(t *testing.T, in url.Values) string {
	t.Helper()
	w := c.form("/calendar/times", in)
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/calendar/times/") {
		t.Fatalf("ask = %d %q %s", w.Code, to, w.Body)
	}
	return to
}

func TestTimeChoiceScreens(t *testing.T) {
	e := newTestEnv(t)
	an, binh, chi, dung := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com"), e.login(t, "dung@example.com")
	day := time.Now().UTC().AddDate(0, 0, 7).Format(dateLayout)
	lacksNone(t, "the event form", an.get("/calendar/events/new").Body.String(), `href="/calendar/times/new"`)
	lacksNone(t, "the calendar", an.get("/calendar").Body.String(), `href="/calendar/times"`)
	lacksNone(t, "the form", an.get("/calendar/times/new").Body.String(), `name="starts"`, `value="`+idOf(binh)+`"`, "data-zone=")
	if w := an.form("/calendar/times", url.Values{"title": {"Họp"}}); w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "data-zone=") {
		t.Errorf("a refused form = %d, or it asks the script to send it again", w.Code)
	}
	path := an.askTimes(t, timesValues(day, url.Values{"private": {"1"}, "note": {"Mang <i>laptop</i>"}, "people": {idOf(binh), idOf(chi)}}))
	author := an.get(path).Body.String()
	lacksNone(t, "the author's screen", author, "Họp &lt;b&gt;quý&lt;/b&gt;", "Mang &lt;i&gt;laptop&lt;/i&gt;", path+"/decide", path+"/close")
	if strings.Contains(author, path+"/answer") {
		t.Error("the author is asked to answer")
	}
	binh.event(t, eventValues(day, url.Values{"title": {"Khám bệnh"}, "private": {"1"}}))
	if got := an.get(path).Body.String(); got != author {
		t.Error("the author's screen changes with someone's private event")
	}
	body := binh.get(path).Body.String()
	lacksNone(t, "the asked person's screen", body, path+"/answer", `name="slot-1"`, `name="slot-2"`, "Bạn đã có việc lúc này")
	if strings.Contains(body, path+"/decide") || strings.Contains(body, path+"/close") || strings.Contains(body, "Khám bệnh") || strings.Contains(body, " checked") {
		t.Error("the asked person is offered to decide, an answer is chosen for them, or the event is named")
	}
	if strings.Contains(chi.get(path).Body.String(), "Bạn đã có việc lúc này") {
		t.Error("chi sees a mark that is binh's")
	}
	if w := binh.form(path+"/answer", url.Values{"slot-1": {"yes"}}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "mọi khung giờ") || !strings.Contains(w.Body.String(), `value="yes" required checked`) {
		t.Errorf("half an answer = %d", w.Code)
	}
	if w := binh.form(path+"/answer", url.Values{"slot-1": {"yes"}, "slot-2": {"maybe"}}); w.Code != http.StatusSeeOther {
		t.Errorf("answer = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "the list", binh.get("/calendar/times").Body.String(), path, "1/2")
	for _, get := range []string{path, "/calendar/times/NOPE"} {
		if w := dung.get(get); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Họp") {
			t.Errorf("someone else opens %s: %d", get, w.Code)
		}
	}
	if strings.Contains(dung.get("/calendar/times").Body.String(), path) {
		t.Error("someone else finds the question in the list")
	}
	first := an.form(path+"/decide", url.Values{"slot": {"1"}})
	second := an.form(path+"/decide", url.Values{"slot": {"1"}})
	to := first.Header().Get("Location")
	if first.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/calendar/events/") || second.Header().Get("Location") != to {
		t.Fatalf("deciding twice = %d %q, %d %q", first.Code, to, second.Code, second.Header().Get("Location"))
	}
	if w := an.form(path+"/decide", url.Values{"slot": {"2"}}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "đã chọn một giờ khác") || !strings.Contains(w.Body.String(), to) {
		t.Errorf("another slot = %d", w.Code)
	}
	if w := binh.form(path+"/answer", url.Values{"slot-1": {"no"}, "slot-2": {"no"}}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "không được lưu") || strings.Contains(w.Body.String(), path+"/answer") {
		t.Errorf("answering a closed question = %d", w.Code)
	}
	lacksNone(t, "the English screen", an.do(http.MethodGet, path, nil, "", false, "Accept-Language", "en").Body.String(), to)
}

func TestTimesAreShownInTheReadersZone(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	day := time.Now().UTC().AddDate(0, 0, 7)
	path := an.askTimes(t, timesValues(day.Format(dateLayout), url.Values{"people": {idOf(binh)}, "starts": {day.Format(dateLayout) + "T05:00", day.Format(dateLayout) + "T14:00"}}))
	in := func(zone string) string { return auth.SessionCookie + "=" + binh.sess + "; " + zoneCookie + "=" + zone }
	utc := binh.do(http.MethodGet, path, nil, "", false, "Cookie", in("UTC")).Body.String()
	lacksNone(t, "a reader in UTC", utc, day.AddDate(0, 0, -1).Format("02/01/2006")+", 22:00 – 23:00", "05:00 – 06:00", "Asia/Ho_Chi_Minh")
	same := binh.do(http.MethodGet, path, nil, "", false, "Cookie", in("Asia%2FBangkok")).Body.String()
	if strings.Contains(same, "Giờ nơi hỏi") {
		t.Error("the author's zone is named although the times are the same")
	}
}

func TestAWrongQuestionKeepsWhatWasTyped(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	day := time.Now().UTC().AddDate(0, 0, 7).Format(dateLayout)
	w := an.form("/calendar/times", timesValues(day, url.Values{"title": {""}, "note": {"giữ lại"}, "people": {idOf(binh)}}))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("no title = %d", w.Code)
	}
	lacksNone(t, "the refused form", w.Body.String(), "giữ lại", `value="`+day+`T14:00"`, `value="`+idOf(binh)+`" checked`, `role="alert"`)
	if n := len(regexp.MustCompile(`name="starts"`).FindAllString(w.Body.String(), -1)); n != 20 {
		t.Errorf("%d fields for a start, want 20", n)
	}
	path := an.askTimes(t, timesValues(day, url.Values{"people": {idOf(binh)}}))
	if w := an.form(path+"/close", url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != path {
		t.Errorf("close = %d", w.Code)
	}
	if body := binh.get(path).Body.String(); strings.Contains(body, path+"/answer") {
		t.Error("a closed question still takes answers")
	}
}

func TestTheRepeatedHourShowsItsOffset(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for start, want := range map[string]string{
		"2027-11-07T04:30:00Z": "07/11/2027 00:30 (UTC-04:00) – 01:30 (UTC-04:00)",
		"2027-11-07T05:30:00Z": "07/11/2027 01:30 (UTC-04:00) – 01:30 (UTC-05:00)",
		"2027-11-07T06:30:00Z": "07/11/2027 01:30 (UTC-05:00) – 02:30 (UTC-05:00)",
		"2027-11-07T07:30:00Z": "07/11/2027 02:30 – 03:30",
		"2027-03-14T06:30:00Z": "14/03/2027 01:30 (UTC-05:00) – 03:30 (UTC-04:00)",
		"2027-11-08T03:30:00Z": "07/11/2027 22:30 – 23:30",
	} {
		at, err := time.Parse(time.RFC3339, start)
		if err != nil {
			t.Fatal(err)
		}
		got := eventWhen("vi", teamevents.Event{Start: at, End: at.Add(time.Hour)}, newYork)
		if want = strings.Replace(want[10:], " ", ", ", 1); !strings.HasSuffix(got, want) {
			t.Errorf("%s = %q, want …%q", start, got, want)
		}
	}
	at := time.Date(2027, 11, 7, 3, 30, 0, 0, time.UTC)
	if got := eventWhen("vi", teamevents.Event{Start: at, End: at.Add(2 * time.Hour)}, newYork); !strings.Contains(got, "23:30 (UTC-04:00)") || !strings.Contains(got, "01:30 (UTC-04:00)") {
		t.Errorf("over midnight into the repeated hour = %q", got)
	}
}

func TestSendingTheFormTwiceAsksOnce(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	once := regexp.MustCompile(`name="once" value="([^"]{16,})"`).FindStringSubmatch(an.get("/calendar/times/new").Body.String())
	if once == nil {
		t.Fatal("the form carries no id")
	}
	in := timesValues(time.Now().UTC().AddDate(0, 0, 7).Format(dateLayout), url.Values{"people": {idOf(binh)}, "once": {once[1]}})
	if first, again := an.askTimes(t, in), an.askTimes(t, in); first != again {
		t.Errorf("twice = %s, %s", first, again)
	}
	in["title"] = []string{""}
	lacksNone(t, "the refused form", an.form("/calendar/times", in).Body.String(), once[1])
}
