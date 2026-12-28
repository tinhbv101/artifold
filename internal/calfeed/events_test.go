package calfeed

import (
	"context"
	"strings"
	"testing"
	"time"

	"teampages/internal/notify"
	"teampages/internal/teamevents"
)

func TestFeedListsTeamEvents(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	an, binh := e.user(t, "an@example.com", "An"), e.user(t, "binh@example.com", "Bình")
	add := func(in teamevents.Input) string {
		t.Helper()
		in.Zone = "Asia/Ho_Chi_Minh"
		ev, err := e.meets.Create(ctx, an, in)
		if err != nil {
			t.Fatal(err)
		}
		return ev.ID
	}
	id := add(teamevents.Input{Title: "Họp, tuần", Start: "2026-12-28T09:00", End: "2026-12-28T10:30", Place: "Phòng 2; tầng 3", Note: "Mang\nlaptop", People: []int64{binh.ID},
		Repeat: teamevents.Repeat{Every: teamevents.Weekly, Times: 2}})
	add(teamevents.Input{Title: "Nghỉ lễ", Start: "2027-01-01", End: "2027-01-02", AllDay: true})
	add(teamevents.Input{Title: "Kín", Start: "2027-01-05T09:00", End: "2027-01-05T10:00", Private: true})
	no := add(teamevents.Input{Title: "Từ chối", Start: "2027-01-05T09:00", End: "2027-01-05T10:00", People: []int64{binh.ID}})
	if err := e.meets.Answer(ctx, binh, no, teamevents.No); err != nil {
		t.Fatal(err)
	}
	tok, err := e.svc.Rotate(ctx, binh.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := e.get(tok, "198.51.100.1").Body.String()
	plain := strings.ReplaceAll(body, "\r\n ", "")
	for _, line := range []string{"UID:" + id + "-20261228@app.example.test", "DTSTART:20261228T020000Z", "DTEND:20261228T033000Z", "DTSTART:20270104T020000Z",
		"SUMMARY:Họp\\, tuần", "LOCATION:Phòng 2\\; tầng 3", "URL:https://app.example.test/calendar/events/" + id + "?day=2027-01-04", "DTSTART;VALUE=DATE:20270101", "DTEND;VALUE=DATE:20270103"} {
		if !strings.Contains(plain, line+"\r\n") {
			t.Errorf("no line %q in\n%s", line, plain)
		}
	}
	if strings.Count(plain, "BEGIN:VEVENT") != 3 || strings.Contains(plain, "Kín") || strings.Contains(plain, "Từ chối") {
		t.Errorf("body:\n%s", plain)
	}
	if err := e.users.RemoveAllowed(ctx, binh.Email); err != nil {
		t.Fatal(err)
	}
	if body := e.get(tok, "198.51.100.1").Body.String(); strings.Contains(body, "VEVENT") {
		t.Errorf("someone who left still sees\n%s", body)
	}
}

func TestFeedSaysWhenItStops(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	an, binh := e.user(t, "an@example.com", "An"), e.user(t, "binh@example.com", "Bình")
	for _, title := range []string{"A", "B"} {
		if _, err := e.meets.Create(ctx, an, teamevents.Input{Title: title, Start: "2026-12-28T09:00", End: "2026-12-28T10:00", Zone: "UTC", Private: true,
			Repeat: teamevents.Repeat{Every: teamevents.Daily, Times: 300}}); err != nil {
			t.Fatal(err)
		}
	}
	for uid, want := range map[int64]bool{an.ID: true, binh.ID: false} {
		tok, err := e.svc.Rotate(ctx, uid)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(e.get(tok, "198.51.100.1").Body.String(), "X-WR-CALDESC"); got != want {
			t.Errorf("user %d: stopped = %v", uid, got)
		}
	}
}

func newMeets(e *env, now func() time.Time) *teamevents.Service {
	return teamevents.New(teamevents.Deps{DB: e.svc.d.DB, Pages: e.ps, Notify: notify.NewStore(e.svc.d.DB, now), AdminEmail: "admin@example.com", Now: now,
		Audit: func(context.Context, int64, string, string, map[string]any) {}, Push: func([]notify.Note) {}})
}

func TestFeedKeepsWhatIsComingAndOnesOwnFirst(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	an, binh := e.user(t, "an@example.com", "An"), e.user(t, "binh@example.com", "Bình")
	add := func(title, day string, times int, people ...int64) {
		t.Helper()
		if _, err := e.meets.Create(ctx, an, teamevents.Input{Title: title, Start: day + "T09:00", End: day + "T10:00", Zone: "UTC", People: people, Repeat: teamevents.Repeat{Every: teamevents.Daily, Times: times}}); err != nil {
			t.Fatal(err)
		}
	}
	now := e.svc.d.Now().UTC()
	at := func(n int) string { return now.AddDate(0, 0, n).Format(time.DateOnly) }
	for i := range 17 {
		add("Đội "+string(rune('A'+i)), at(-29), 60)
	}
	add("Của Bình", at(1), 1, binh.ID)
	add("Xa của Bình", at(300), 1, binh.ID)
	tok, err := e.svc.Rotate(ctx, binh.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(e.get(tok, "198.51.100.1").Body.String(), "\r\n ", "")
	if n := strings.Count(body, "BEGIN:VEVENT"); n != teamevents.MaxListed {
		t.Errorf("%d events", n)
	}
	for _, line := range []string{"SUMMARY:Của Bình\r\n", "SUMMARY:Xa của Bình\r\n", "DTSTART:" + now.Format("20060102") + "T090000Z", "X-WR-CALDESC"} {
		if !strings.Contains(body, line) {
			t.Errorf("no %q", line)
		}
	}
	if old := "DTSTART:" + now.AddDate(0, 0, -5).Format("20060102"); strings.Contains(body, old) {
		t.Error("the past takes the room of what is coming")
	}
}

func TestFeedStillHasThePast(t *testing.T) {
	e := newEnv(t)
	an := e.user(t, "an@example.com", "An")
	day := e.svc.d.Now().UTC().AddDate(0, 0, -10).Format(time.DateOnly)
	if _, err := e.meets.Create(context.Background(), an, teamevents.Input{Title: "Đã qua", Start: day + "T09:00", End: day + "T10:00", Zone: "UTC"}); err != nil {
		t.Fatal(err)
	}
	tok, err := e.svc.Rotate(context.Background(), an.ID)
	if err != nil {
		t.Fatal(err)
	}
	if body := e.get(tok, "198.51.100.1").Body.String(); strings.Count(body, "BEGIN:VEVENT") != 1 || strings.Contains(body, "X-WR-CALDESC") {
		t.Errorf("body:\n%s", body)
	}
}

func TestFeedCutsTheOldestFirst(t *testing.T) {
	e := newEnv(t)
	an := e.user(t, "an@example.com", "An")
	now := e.svc.d.Now().UTC()
	day := now.AddDate(0, 0, -29).Format(time.DateOnly)
	for range 10 {
		if _, err := e.meets.Create(context.Background(), an, teamevents.Input{Title: "Họp", Start: day + "T09:00", End: day + "T10:00", Zone: "UTC", Repeat: teamevents.Repeat{Every: teamevents.Daily, Times: 60}}); err != nil {
			t.Fatal(err)
		}
	}
	tok, err := e.svc.Rotate(context.Background(), an.ID)
	if err != nil {
		t.Fatal(err)
	}
	body := e.get(tok, "198.51.100.1").Body.String()
	for n, want := range map[int]bool{-3: true, -12: true, -28: false} {
		if got := strings.Contains(body, "DTSTART:"+now.AddDate(0, 0, n).Format("20060102")); got != want {
			t.Errorf("day %d is there: %v", n, got)
		}
	}
}
