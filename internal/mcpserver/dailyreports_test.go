package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/dailyreport"
	"teampages/internal/notify"
	"teampages/internal/teamevents"
	"teampages/internal/timeoff"
)

func (e *env) askReports(t *testing.T) {
	t.Helper()
	quiet := func([]notify.Note) {}
	meets := teamevents.New(teamevents.Deps{DB: e.db, Notify: e.notes, AdminEmail: e.store.AdminEmail(), Now: time.Now, Push: quiet})
	off := timeoff.New(timeoff.Deps{DB: e.db, AdminEmail: e.store.AdminEmail(), Now: time.Now, Notify: e.notes, Push: quiet})
	if err := dailyreport.New(dailyreport.Deps{DB: e.db, Events: meets, TimeOff: off, Notify: e.notes, AdminEmail: e.store.AdminEmail(), Now: time.Now, Push: quiet}).Run(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestMCP_DailyReports(t *testing.T) {
	e := newEnv(t)
	_, keyA := e.user(t, "a@example.com")
	_, keyB := e.user(t, "b@example.com")
	_, keyC := e.user(t, "c@example.com")
	a, b, c := e.session(t, keyA), e.session(t, keyB), e.session(t, keyC)
	now := time.Now().UTC()
	ahead, zone := 12-now.Hour(), "Etc/GMT"
	if ahead != 0 {
		zone += fmt.Sprintf("%+d", -ahead)
	}
	day := now.Add(time.Duration(ahead) * time.Hour).Format(time.DateOnly)
	title, clock, days, questions, people := "Họp nhanh", "12:00", dailyreport.Weekdays(), []string{"Hôm nay?"}, []string{"b@example.com"}
	var out DailyReportWriteOut
	mustCall(t, a, "daily_report_write", DailyReportWriteIn{Body: dailyreport.Body{Title: &title, Timezone: zone, Time: &clock, Weekdays: &days, Questions: &questions, People: &people}}, &out)
	if out.Report == nil || !out.Report.CanEdit || out.Report.Day != nil {
		t.Fatalf("created = %+v", out)
	}
	id := out.Report.ID
	e.askReports(t)
	var list dailyreport.Listing
	mustCall(t, b, "daily_reports", DailyReportsIn{}, &list)
	if len(list.Items) != 1 || !list.Items[0].WaitingForYou {
		t.Errorf("b lists %+v", list)
	}
	list = dailyreport.Listing{}
	if mustCall(t, c, "daily_reports", DailyReportsIn{}, &list); len(list.Items) != 0 {
		t.Errorf("c lists %+v", list)
	}
	answer := &dailyreport.AnswerBody{Day: day, Answers: []string{"xong"}}
	other := "x"
	for _, x := range []struct {
		name     string
		in, none any
	}{
		{"daily_reports", DailyReportsIn{ID: id}, DailyReportsIn{ID: "NOPE"}},
		{"daily_report_write", DailyReportWriteIn{ID: id, Answer: answer}, DailyReportWriteIn{ID: "NOPE", Answer: answer}},
		{"daily_report_write", DailyReportWriteIn{ID: id, Stop: true}, DailyReportWriteIn{ID: "NOPE", Stop: true}},
		{"daily_report_write", DailyReportWriteIn{ID: id, Document: &DailyReportDocument{Day: day}}, DailyReportWriteIn{ID: "NOPE", Document: &DailyReportDocument{Day: day}}},
		{"daily_report_write", DailyReportWriteIn{ID: id, Body: dailyreport.Body{Title: &other}}, DailyReportWriteIn{ID: "NOPE", Body: dailyreport.Body{Title: &other}}},
	} {
		if hidden, none := call(t, c, x.name, x.in, nil), call(t, c, x.name, x.none, nil); hidden == "" || hidden != none {
			t.Errorf("%s tells a hidden report (%q) from none (%q)", x.name, hidden, none)
		}
	}
	for _, in := range []DailyReportWriteIn{{}, {ID: id}, {Stop: true}, {Answer: answer}, {ID: id, Stop: true, Answer: answer}, {ID: id, Stop: true, Body: dailyreport.Body{Title: &other}}} {
		if msg := call(t, a, "daily_report_write", in, nil); msg == "" || strings.Contains(msg, "internal error") {
			t.Errorf("%+v = %q", in, msg)
		}
	}
	mustCall(t, b, "daily_report_write", DailyReportWriteIn{ID: id, Answer: answer}, &out)
	if d := out.Report.Day; d == nil || d.Version != 1 || d.People[0].Answers[0] != "xong" {
		t.Errorf("answered = %+v", out.Report)
	}
	if msg := call(t, b, "daily_report_write", DailyReportWriteIn{ID: id, Answer: &dailyreport.AnswerBody{Day: day, Answers: []string{"đè"}}}, nil); !strings.Contains(msg, "changed") {
		t.Errorf("an old version = %q", msg)
	}
	if msg := call(t, b, "daily_report_write", DailyReportWriteIn{ID: id, Stop: true}, nil); !strings.Contains(msg, "author") {
		t.Errorf("a person asked stops: %q", msg)
	}
	out = DailyReportWriteOut{}
	mustCall(t, b, "daily_report_write", DailyReportWriteIn{ID: id, Document: &DailyReportDocument{Day: day}}, &out)
	if !strings.HasSuffix(out.DocumentURL, "/a/"+out.DocumentID) || call(t, b, "read", map[string]any{"id": out.DocumentID}, nil) != "" || call(t, a, "read", map[string]any{"id": out.DocumentID}, nil) == "" {
		t.Errorf("document = %+v", out)
	}
	read := e.session(t, e.scopedKey(t, "b@example.com", apikey.ScopeRead))
	list = dailyreport.Listing{}
	mustCall(t, read, "daily_reports", DailyReportsIn{ID: id, Day: day}, &list)
	if len(list.Items) != 1 || list.Items[0].Day == nil || len(list.Items[0].Day.People) != 1 || list.Items[0].Day.People[0].Answers[0] != "xong" {
		t.Errorf("a read-only key reads %+v", list)
	}
	if msg := call(t, read, "daily_report_write", DailyReportWriteIn{ID: id, Answer: answer}, nil); !strings.Contains(msg, "read-only") {
		t.Errorf("a read-only key answers: %q", msg)
	}
	mustCall(t, a, "daily_report_write", DailyReportWriteIn{ID: id, Stop: true}, &out)
	if !out.Report.Stopped {
		t.Errorf("stopped = %+v", out.Report)
	}
}
