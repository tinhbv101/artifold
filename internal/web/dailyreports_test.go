package web

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/dailyreport"
)

func noonZone() (zone, day string) {
	now := time.Now().UTC()
	ahead := 12 - now.Hour()
	zone = "Etc/GMT"
	if ahead != 0 {
		zone += fmt.Sprintf("%+d", -ahead)
	}
	return zone, now.Add(time.Duration(ahead) * time.Hour).Format(time.DateOnly)
}

func reportValues(more url.Values) url.Values {
	zone, _ := noonZone()
	v := url.Values{"title": {"Họp <b>nhanh</b>"}, "zone": {zone}, "time": {"12:00"}, "weekdays": dailyreport.Weekdays(), "questions": {"Hôm <i>qua</i>?", "", "Hôm nay?"}}
	for k, s := range more {
		v[k] = s
	}
	return v
}

func (e testEnv) askReports(t *testing.T) {
	t.Helper()
	if err := e.deps.Reports.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func (c client) newReport(t *testing.T, more url.Values) string {
	t.Helper()
	w := c.form(dailyreport.Path, reportValues(more))
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(to, dailyreport.Path+"/") {
		t.Fatalf("create = %d %q %s", w.Code, to, w.Body)
	}
	return to
}

func TestDailyReportScreens(t *testing.T) {
	e := newTestEnv(t)
	an, binh, chi, admin := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com"), e.login(t, "admin@example.com")
	_, day := noonZone()
	lacksNone(t, "the form", an.get(dailyreport.Path+"/new").Body.String(), `name="questions"`, `name="time"`, `value="`+idOf(binh)+`"`, `value="`+idOf(an)+`"`, `name="once"`)
	path := an.newReport(t, url.Values{"people": {idOf(binh)}})
	if body := an.get(path).Body.String(); strings.Contains(body, path+"/answer") || strings.Contains(body, path+"/document") {
		t.Error("before anyone was asked there is something to answer or to keep")
	}
	e.askReports(t)
	lacksNone(t, "the list", binh.get(dailyreport.Path).Body.String(), path, "Chờ bạn trả lời", "Họp &lt;b&gt;nhanh&lt;/b&gt;")
	lacksNone(t, "the notices", binh.get("/activity").Body.String(), "Đến lúc trả lời", path+"?day="+day)
	mine := binh.get(path).Body.String()
	lacksNone(t, "the screen to answer", mine, path+"/answer", "Hôm &lt;i&gt;qua&lt;/i&gt;?", `name="version" value="0"`, `name="day" value="`+day+`"`, "Chưa trả lời", "một năm")
	if strings.Contains(mine, path+"/edit") || strings.Contains(mine, path+"/stop") {
		t.Error("a person asked is offered to change the report")
	}
	in := url.Values{"day": {day}, "version": {"0"}, "answers": {"**xong**\n<script>", ""}}
	if w := binh.form(path+"/answer", in); w.Code != http.StatusSeeOther {
		t.Fatalf("answer = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "the author's screen", an.get(path).Body.String(), "**xong**\n&lt;script&gt;", path+"/edit", path+"/stop", path+"/document")
	w := binh.form(path+"/answer", url.Values{"day": {day}, "version": {"0"}, "answers": {"tab cũ", ""}})
	lacksNone(t, "the older tab", w.Body.String(), "tab cũ</textarea>", "**xong**\n&lt;script&gt;", `role="alert"`, `name="version" value="1"`)
	if w.Code != http.StatusConflict {
		t.Errorf("an older tab = %d", w.Code)
	}
	w = binh.form(path+"/answer", url.Values{"day": {day}, "version": {"1"}, "answers": {"giữ lại" + strings.Repeat("a", dailyreport.MaxAnswer), ""}})
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "giữ lạiaaa") {
		t.Errorf("a refused answer = %d", w.Code)
	}
	for _, who := range []client{chi, admin} {
		for _, get := range []string{path, path + "/edit", dailyreport.Path + "/NOPE"} {
			if w := who.get(get); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "nhanh&lt;") {
				t.Errorf("someone else opens %s: %d", get, w.Code)
			}
		}
		if strings.Contains(who.get(dailyreport.Path).Body.String(), path) || strings.Contains(who.get("/activity").Body.String(), path) {
			t.Error("someone else finds the report")
		}
	}
	if log := admin.get("/admin/audit").Body.String(); strings.Contains(log, "nhanh&lt;") || strings.Contains(log, "daily_report") {
		t.Error("the audit log names the report")
	}
	w = binh.form(path+"/document", url.Values{"day": {day}, "week": {"1"}})
	if to := w.Header().Get("Location"); w.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/a/") || binh.get(to).Code != http.StatusOK || an.get(to).Code != http.StatusNotFound {
		t.Errorf("document = %d %q", w.Code, to)
	}
	var logged string
	if err := e.db.QueryRow(`SELECT group_concat(action || details) FROM audit_log`).Scan(&logged); err != nil || !strings.Contains(logged, "Tổng hợp") || strings.Contains(logged, "nhanh") {
		t.Errorf("the audit log after a document = %s, %v", logged, err)
	}
	if w := binh.get(path + "/edit"); w.Code != http.StatusForbidden {
		t.Errorf("a person asked opens the edit form: %d", w.Code)
	}
	if w := binh.form(path+"/stop", url.Values{}); w.Code < 400 {
		t.Errorf("a person asked stops = %d", w.Code)
	}
	if w := an.form(path+"/stop", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("stop = %d", w.Code)
	}
	stopped := binh.get(path).Body.String()
	lacksNone(t, "a stopped report", stopped, "Đã dừng")
	if strings.Contains(stopped, path+"/answer") {
		t.Error("a stopped report still offers to answer")
	}
	w = binh.form(path+"/answer", url.Values{"day": {day}, "version": {"1"}, "answers": {"quá muộn", ""}})
	lacksNone(t, "an answer after the stop", w.Body.String(), "quá muộn</textarea>", "đã dừng, nên", "readonly")
	if strings.Contains(w.Body.String(), "Lưu câu trả lời") {
		t.Error("an answer after the stop can be saved again")
	}
	an.form("/settings/lang", url.Values{"lang": {"en"}})
	lacksNone(t, "the English screen", an.get(path).Body.String(), "Stopped", "one year")
}

func TestChangingAReportOnTheScreen(t *testing.T) {
	e := newTestEnv(t)
	an, binh, chi := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com")
	path := an.newReport(t, url.Values{"people": {idOf(an), idOf(binh)}})
	form := an.get(path + "/edit").Body.String()
	lacksNone(t, "the edit form", form, `value="Hôm &lt;i&gt;qua&lt;/i&gt;?"`, `value="`+idOf(binh)+`" checked`, `value="`+idOf(an)+`" checked`, `name="version" value="1"`, "ngày mai")
	if regexp.MustCompile(`name="(zone|workspace)"`).MatchString(form) {
		t.Error("the zone or the workspace can be changed")
	}
	if w := an.form(path, reportValues(url.Values{"version": {"1"}, "people": {idOf(binh), idOf(chi)}, "questions": {"Mới?"}})); w.Code != http.StatusSeeOther {
		t.Fatalf("change = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "the edit form after a change", an.get(path+"/edit").Body.String(), `value="Mới?"`, `value="`+idOf(chi)+`" checked`)
	w := an.form(path, reportValues(url.Values{"version": {"1"}, "title": {"Từ tab cũ"}, "people": {idOf(binh)}}))
	lacksNone(t, "an older form", w.Body.String(), `value="Từ tab cũ"`, `role="alert"`, `name="version" value="2"`)
	if w.Code != http.StatusConflict || chi.get(path).Code != http.StatusOK {
		t.Errorf("an older form = %d", w.Code)
	}
	w = an.form(path, reportValues(url.Values{"version": {"2"}, "title": {""}, "people": {idOf(binh)}, "questions": {"giữ?"}}))
	lacksNone(t, "a refused form", w.Body.String(), `value="giữ?"`, `role="alert"`)
	if w.Code != http.StatusBadRequest {
		t.Errorf("no title = %d", w.Code)
	}
	w = an.form(dailyreport.Path, reportValues(url.Values{"time": {""}, "people": {idOf(binh)}, "once": {"k1"}}))
	lacksNone(t, "a refused new form", w.Body.String(), `value="k1"`, `value="`+idOf(binh)+`" checked`, `role="alert"`)
}

var versionField = regexp.MustCompile(`name="version" value="(\d+)"`)

func TestARefusedAnswerDoesNotHideTheOtherTab(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	_, day := noonZone()
	path := an.newReport(t, url.Values{"people": {idOf(binh)}})
	e.askReports(t)
	send := func(version, text string) *httptest.ResponseRecorder {
		return binh.form(path+"/answer", url.Values{"day": {day}, "version": {version}, "answers": {text, ""}})
	}
	long := strings.Repeat("a", dailyreport.MaxAnswer+1)
	send("0", "một")
	w := send("1", long)
	if v := versionField.FindStringSubmatch(w.Body.String()); w.Code != http.StatusBadRequest || v == nil || v[1] != "1" {
		t.Errorf("a long answer = %d, version %v", w.Code, v)
	}
	send("1", "từ tab kia")
	if w = send("1", long); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), "từ tab kia") || !strings.Contains(w.Body.String(), long) {
		t.Errorf("a long answer from the older tab = %d", w.Code)
	}
	if w = send("1", "rút ngắn"); w.Code != http.StatusConflict {
		t.Errorf("the shortened answer = %d", w.Code)
	}
	lacksNone(t, "the report", an.get(path).Body.String(), "từ tab kia")
}

func TestTheFullestAnswerFitsTheForm(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	_, day := noonZone()
	path := an.newReport(t, url.Values{"people": {idOf(binh)}, "questions": {"1?", "2?", "3?", "4?", "5?"}})
	e.askReports(t)
	for version, letter := range []string{"ộ", "😀"} {
		answers := slices.Repeat([]string{strings.Repeat(letter, dailyreport.MaxAnswer)}, dailyreport.MaxQuestions)
		if w := binh.form(path+"/answer", url.Values{"day": {day}, "version": {strconv.Itoa(version)}, "answers": answers}); w.Code != http.StatusSeeOther {
			t.Errorf("five full answers of %s = %d", letter, w.Code)
		}
	}
}

func TestDailyReportFormsNeedTheirToken(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	_, day := noonZone()
	path := an.newReport(t, url.Values{"people": {idOf(an), idOf(binh)}})
	e.askReports(t)
	for to, v := range map[string]url.Values{
		dailyreport.Path:   reportValues(url.Values{"people": {idOf(binh)}}),
		path:               reportValues(url.Values{"people": {idOf(binh)}, "version": {"1"}}),
		path + "/answer":   {"day": {day}, "version": {"0"}, "answers": {"a", ""}},
		path + "/stop":     {},
		path + "/document": {"day": {day}},
	} {
		v.Set("csrf", "wrong")
		if w := an.do(http.MethodPost, to, strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
			t.Errorf("%s with a wrong token = %d", strings.TrimPrefix(to, path), w.Code)
		}
	}
	lacksNone(t, "the report", an.get(path).Body.String(), path+"/stop", "Chưa trả lời")
}
