package timeoff

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/audit"
	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

var (
	ctx = context.Background()
	ict = time.FixedZone("ICT", 7*3600)
)

type env struct {
	*Service
	*testing.T
	db     *sql.DB
	users  *auth.Store
	log    *audit.Log
	now    time.Time
	pushed []notify.Note
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	e := &env{T: t, db: d, now: time.Date(2027, 1, 1, 0, 5, 0, 0, ict)}
	clock := func() time.Time { return e.now }
	e.users, e.log = auth.NewStore(d, "admin@example.com", time.Hour, clock), audit.New(d, clock)
	e.Service = New(Deps{DB: d, AdminEmail: "admin@example.com", Now: clock, Notify: notify.NewStore(d, clock), Audit: e.log.Record,
		Push: func(n []notify.Note) { e.pushed = append(e.pushed, n...) }})
	return e
}

func (e *env) must(err error) {
	e.Helper()
	if err != nil {
		e.Fatal(err)
	}
}

func (e *env) user(name string) auth.User {
	e.Helper()
	email := name + "@example.com"
	e.must(e.users.AddAllowed(ctx, email))
	u, err := e.users.UpsertUser(ctx, email, name, "")
	e.must(err)
	return u
}

func (e *env) off(by, person auth.User, from, to string, part Part) Entry {
	e.Helper()
	x, err := e.Save(ctx, by, Input{Person: person.ID, From: from, To: to, Part: part})
	e.must(err)
	return x
}

func (e *env) guest(u auth.User) {
	e.Helper()
	_, err := e.db.Exec(`INSERT OR IGNORE INTO pages(id, owner_id, title, current_version, created_at, updated_at) VALUES ('g', 1, 'G', 1, 1, 1);
		INSERT INTO page_guests(page_id, email, role, invited_by, created_at, expires_at) VALUES ('g', ?1, 'view', 1, 1, 9999999999);
		DELETE FROM allowed_emails WHERE email = ?1`, u.Email)
	e.must(err)
}

func (d Days) text() string {
	var out []string
	for _, day := range slices.Sorted(maps.Keys(d)) {
		out = append(out, fmt.Sprint(day[5:], "=", int(d[day])))
	}
	return strings.Join(out, " ")
}

func TestOverlapsHalvesAndHolidaysAddUp(t *testing.T) {
	e := newEnv(t)
	admin, an, binh := e.user("admin"), e.user("an"), e.user("binh")
	e.off(an, an, "2026-12-30", "2027-01-04", Whole)
	e.off(an, an, "2027-01-04", "2027-01-05", Morning)
	e.off(an, an, "2027-01-05", "2027-01-05", Afternoon)
	e.off(an, an, "2027-01-06", "2027-01-06", Afternoon)
	e.must(e.AddHoliday(ctx, admin, Holiday{From: "2027-01-01", To: "2027-01-02", Name: "Tết"}))
	e.must(e.AddHoliday(ctx, admin, Holiday{From: "2027-01-06", To: "2027-01-06", Name: "Lễ"}))
	got, err := e.Away(ctx, e.db, []int64{an.ID, binh.ID, 99}, "2026-12-31", "2027-01-07")
	e.must(err)
	if len(got) != 2 || got[an.ID].text() != "12-31=3 01-01=3 01-02=3 01-03=3 01-04=3 01-05=3 01-06=3" || got[binh.ID].text() != "01-01=3 01-02=3 01-06=3" {
		t.Errorf("away = %v", got)
	}
	if n := got[an.ID].Halves("2027-01-01", "2027-01-07"); n != 8 {
		t.Errorf("working halves away = %d, want 8", n)
	}
	for _, x := range []struct {
		from, to string
		all      bool
	}{{"2026-12-31", "2027-01-06", true}, {"2026-12-31", "2027-01-07", false}, {"2027-01-02", "2027-01-03", true}, {"2027-01-07", "2027-01-07", false}} {
		if got[an.ID].All(x.from, x.to) != x.all {
			t.Errorf("all of %s to %s = %v", x.from, x.to, !x.all)
		}
	}
	if (Days{"2027-01-09": Whole}).All("2027-01-09", "2027-01-10") {
		t.Error("a Sunday at work counts as away")
	}
	if (Days{"2027-01-08": Morning}).All("2027-01-08", "2027-01-08") {
		t.Error("half a day counts as a whole one")
	}
	for _, bad := range [][2]string{{"x", "2027-01-01"}, {"2027-01-02", "2027-01-01"}, {"2027-01-01", "2097-01-01"}} {
		if _, err := e.Away(ctx, e.db, []int64{an.ID}, bad[0], bad[1]); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%v = %v", bad, err)
		}
	}
}

func TestAwayAtUsesTheTeamsTimeZone(t *testing.T) {
	e := newEnv(t)
	an := e.user("an")
	e.off(an, an, "2027-01-01", "2027-01-01", Morning)
	at := func(day, hour, minute int) time.Time { return time.Date(2026, 12, day, hour, minute, 0, 0, time.UTC) }
	for _, x := range []struct {
		name       string
		zone       *time.Location
		start, end time.Time
		want       string
	}{
		{"+07 just after midnight", ict, at(31, 17, 5), at(31, 18, 0), "01-01=1"},
		{"+07 just before midnight", ict, at(31, 16, 0), at(31, 17, 0), ""},
		{"+07 until noon", ict, at(32, 4, 0), at(32, 5, 0), "01-01=1"},
		{"+07 from noon", ict, at(32, 5, 0), at(32, 6, 0), ""},
		{"+07 over noon", ict, at(32, 4, 30), at(32, 5, 30), "01-01=1"},
		{"+07 an instant", ict, at(31, 17, 0), at(31, 17, 0), "01-01=1"},
		{"UTC, the year before", time.UTC, at(31, 17, 5), at(31, 18, 0), ""},
		{"UTC over the year end", time.UTC, at(31, 23, 0), at(32, 1, 0), "01-01=1"},
	} {
		e.now = e.now.In(x.zone)
		got, err := e.AwayAt(ctx, e.db, []int64{an.ID}, x.start, x.end)
		e.must(err)
		if got[an.ID].text() != x.want || x.want == "" && len(got) != 0 {
			t.Errorf("%s = %v, want %q", x.name, got, x.want)
		}
	}
	e.now = time.Date(2026, 12, 31, 17, 5, 0, 0, time.UTC)
	if e.Today() != "2026-12-31" {
		t.Errorf("today in UTC = %s", e.Today())
	}
	if e.now = e.now.In(ict); e.Today() != "2027-01-01" {
		t.Errorf("today at +07 = %s", e.Today())
	}
}

func TestOnlyMembersSeeAndAreSeen(t *testing.T) {
	e := newEnv(t)
	an, binh, chi := e.user("an"), e.user("binh"), e.user("chi")
	for _, u := range []auth.User{an, binh, chi} {
		e.off(u, u, "2027-01-04", "2027-01-04", Whole)
	}
	seen := func(u auth.User) string {
		list, _, err := e.List(ctx, u, Query{})
		if errors.Is(err, pages.ErrNotFound) {
			return "closed"
		}
		e.must(err)
		var out []string
		for _, x := range list {
			out = append(out, fmt.Sprint(x.Name, x.CanEdit))
		}
		return strings.Join(out, " ")
	}
	if got := seen(an); got != "antrue binhfalse chifalse" {
		t.Errorf("an sees %s", got)
	}
	e.guest(binh)
	_, err := e.db.Exec(`DELETE FROM allowed_emails WHERE email = ?`, chi.Email)
	e.must(err)
	if got := seen(an); got != "antrue" {
		t.Errorf("an sees a guest or someone who left: %s", got)
	}
	away, err := e.Away(ctx, e.db, []int64{an.ID, binh.ID, chi.ID}, "2027-01-04", "2027-01-04")
	e.must(err)
	if len(away) != 1 || away[an.ID] == nil {
		t.Errorf("away = %v", away)
	}
	for _, u := range []auth.User{{ID: binh.ID}, {ID: chi.ID}, {ID: an.ID, External: true}} {
		if got := seen(u); got != "closed" {
			t.Errorf("user %d sees %s", u.ID, got)
		}
		if _, err := e.Save(ctx, u, Input{From: "2027-01-05", To: "2027-01-05", Part: Whole}); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("user %d saves: %v", u.ID, err)
		}
		if _, err := e.Holidays(ctx, u, "", ""); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("user %d reads holidays: %v", u.ID, err)
		}
	}
}

func TestOnlyThePersonAndAnAdministratorChangeDays(t *testing.T) {
	e := newEnv(t)
	admin, an, binh := e.user("admin"), e.user("an"), e.user("binh")
	facts := func() string {
		list, err := e.log.List(ctx, audit.Filter{})
		e.must(err)
		var out []string
		for _, x := range list {
			if strings.HasPrefix(x.Action, "time_off") || strings.HasPrefix(x.Action, "holiday") {
				out = append(out, x.Action+x.Details)
			}
		}
		return strings.Join(out, "\n")
	}
	own := e.off(an, an, "2027-01-04", "2027-01-05", Whole)
	if _, err := e.Save(ctx, an, Input{ID: own.ID, From: "2027-01-04", To: "2027-01-06", Part: Morning}); err != nil {
		t.Fatal(err)
	}
	if facts() != "" || len(e.pushed) != 0 {
		t.Errorf("own days were audited or told: %s %v", facts(), e.pushed)
	}
	for name, err := range map[string]error{
		"change": second(e.Save(ctx, binh, Input{ID: own.ID, From: "2027-01-04", To: "2027-01-04", Part: Whole})),
		"add":    second(e.Save(ctx, binh, Input{Person: an.ID, From: "2027-02-04", To: "2027-02-04", Part: Whole})),
		"delete": e.Delete(ctx, binh, own.ID),
	} {
		if !errors.Is(err, pages.ErrForbidden) {
			t.Errorf("%s by another member = %v", name, err)
		}
	}
	if _, err := e.Save(ctx, admin, Input{ID: own.ID, From: "2027-01-04", To: "2027-01-06", Part: Morning}); err != nil || len(e.pushed) != 0 {
		t.Errorf("a save that changes nothing: %v %v", err, e.pushed)
	}
	if x, err := e.Save(ctx, admin, Input{ID: own.ID, Person: binh.ID, From: "2027-01-04", To: "2027-01-04", Part: Whole}); err != nil || x.UserID != an.ID {
		t.Errorf("administrator = %+v %v", x, err)
	}
	e.off(admin, an, "2027-03-01", "2027-03-01", Whole)
	e.off(admin, an, "2027-03-01", "2027-03-01", Whole)
	e.must(e.Delete(ctx, admin, own.ID))
	e.off(admin, admin, "2027-03-01", "2027-03-01", Whole)
	var told []string
	for _, n := range e.pushed {
		told = append(told, fmt.Sprint(n.UserID == an.ID, " ", notify.TimeOffText("vi", n, "Quản trị")))
	}
	if got := strings.Join(told, "\n"); got != "true Quản trị đã sửa ngày vắng của bạn\ntrue Quản trị đã thêm ngày vắng cho bạn\ntrue Quản trị đã xoá ngày vắng của bạn" {
		t.Errorf("told:\n%s", got)
	}
	one := `time_off_edit{"person":"an@example.com"}`
	if facts() != one+"\n"+one+"\n"+one {
		t.Errorf("audit:\n%s", facts())
	}
	var stored int
	e.must(e.db.QueryRow(`SELECT count(*) FROM notifications WHERE user_id = ?`, an.ID).Scan(&stored))
	if stored != 3 {
		t.Errorf("stored notes = %d", stored)
	}
}

func second[T any](_ T, err error) error { return err }

func TestInputIsChecked(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an"), e.user("binh")
	for _, in := range []Input{
		{From: "", To: "2027-01-01", Part: Whole}, {From: "2027-01-02", To: "2027-01-01", Part: Whole}, {From: "2027-02-30", To: "2027-03-01", Part: Whole},
		{From: "2027-01-01", To: "2028-01-02", Part: Whole}, {From: "1999-01-01", To: "1999-01-01", Part: Whole}, {From: "2101-01-01", To: "2101-01-01", Part: Whole},
		{From: "2027-01-01", To: "2027-01-01"}, {From: "2027-01-01", To: "2027-01-01", Part: 4},
	} {
		if _, err := e.Save(ctx, an, in); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%+v = %v", in, err)
		}
	}
	first := e.off(an, an, "2027-01-04", "2027-01-04", Whole)
	if again := e.off(an, an, "2027-01-04", "2027-01-04", Whole); again.ID != first.ID {
		t.Errorf("the same days twice = %d and %d", first.ID, again.ID)
	}
	other := e.off(an, an, "2027-01-05", "2027-01-05", Whole)
	if _, err := e.Save(ctx, an, Input{ID: other.ID, From: "2027-01-04", To: "2027-01-04", Part: Whole}); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a change into the same days = %v", err)
	}
	if err := e.Delete(ctx, an, 999); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("no such days = %v", err)
	}
	if err := e.AddHoliday(ctx, binh, Holiday{From: "2027-01-01", To: "2027-01-01", Name: "x"}); !errors.Is(err, pages.ErrForbidden) {
		t.Errorf("a member adds a holiday: %v", err)
	}
	_, err := e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?) INSERT INTO time_off(user_id, from_day, to_day, part) SELECT ?, date('2030-01-01', i || ' days'), date('2030-01-01', i || ' days'), 3 FROM n`, MaxOwn, binh.ID)
	e.must(err)
	if _, err := e.Save(ctx, binh, Input{From: "2027-01-04", To: "2027-01-04", Part: Whole}); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("too many = %v", err)
	}
	_, err = e.db.Exec(`INSERT INTO time_off(user_id, from_day, to_day, part) SELECT ?, from_day, to_day, 1 FROM time_off WHERE user_id = ?`, an.ID, binh.ID)
	e.must(err)
	if list, more, err := e.List(ctx, an, Query{}); err != nil || len(list) != MaxListed || !more {
		t.Errorf("list = %d %v %v", len(list), more, err)
	}
}

func TestHolidays(t *testing.T) {
	e := newEnv(t)
	admin, an := e.user("admin"), e.user("an")
	for _, bad := range []Holiday{{From: "2027-01-01", To: "2027-01-01"}, {From: "2027-01-02", To: "2027-01-01", Name: "x"}, {From: "2027-01-01", To: "2027-01-01", Name: strings.Repeat("x", MaxName+1)}} {
		if err := e.AddHoliday(ctx, admin, bad); !errors.Is(err, pages.ErrInvalid) {
			t.Errorf("%+v = %v", bad, err)
		}
	}
	e.must(e.AddHoliday(ctx, admin, Holiday{From: "2027-02-05", To: "2027-02-11", Name: " Tết  Nguyên đán "}))
	e.must(e.AddHoliday(ctx, admin, Holiday{From: "2027-02-05", To: "2027-02-11", Name: "Tết Nguyên đán"}))
	list, err := e.Holidays(ctx, an, "2027-02-11", "2027-03-01")
	if err != nil || len(list) != 1 || list[0].Name != "Tết Nguyên đán" {
		t.Fatalf("holidays = %+v %v", list, err)
	}
	if none, err := e.Holidays(ctx, an, "2027-02-12", ""); err != nil || len(none) != 0 {
		t.Errorf("after the holiday = %+v %v", none, err)
	}
	if err := e.DeleteHoliday(ctx, an, list[0].ID); !errors.Is(err, pages.ErrForbidden) {
		t.Errorf("a member deletes a holiday: %v", err)
	}
	e.must(e.DeleteHoliday(ctx, admin, list[0].ID))
	if err := e.DeleteHoliday(ctx, admin, list[0].ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("deleted twice = %v", err)
	}
}

func TestAnAdministratorKeepsUpTheDaysOfSomeoneWhoLeft(t *testing.T) {
	e := newEnv(t)
	admin, an, binh := e.user("admin"), e.user("an"), e.user("binh")
	kept := e.off(an, an, "2027-01-04", "2027-01-05", Whole)
	also := e.off(an, an, "2027-02-04", "2027-02-05", Whole)
	_, err := e.db.Exec(`DELETE FROM allowed_emails WHERE email = ?`, an.Email)
	e.must(err)
	names := func(list []Person, err error) string {
		e.must(err)
		var out []string
		for _, p := range list {
			out = append(out, fmt.Sprint(p.Name, p.Left))
		}
		return strings.Join(out, " ")
	}
	if got := names(e.People(ctx, admin)); got != "adminfalse antrue binhfalse" {
		t.Errorf("the administrator chooses from %s", got)
	}
	if got := names(e.People(ctx, binh)); got != "binhfalse" {
		t.Errorf("a member chooses from %s", got)
	}
	if got := names(e.Members(ctx, admin)); got != "adminfalse binhfalse" {
		t.Errorf("members = %s", got)
	}
	for name, x := range map[string]struct {
		by     auth.User
		person int64
		want   int
	}{"everyone's": {admin, 0, 0}, "the administrator, one person": {admin, an.ID, 2}, "a member, one person": {binh, an.ID, 0}} {
		if list, _, err := e.List(ctx, x.by, Query{Person: x.person}); err != nil || len(list) != x.want {
			t.Errorf("%s list = %+v %v", name, list, err)
		}
	}
	if l, err := e.Listing(ctx, admin, "", "", an.Email); err != nil || len(l.Items) != 2 {
		t.Errorf("listing by address = %+v %v", l, err)
	}
	if _, err := e.Listing(ctx, binh, "", "", an.Email); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a member lists by address: %v", err)
	}
	for name, err := range map[string]error{"get": second(e.Get(ctx, binh, kept.ID)), "change": second(e.Save(ctx, binh, Input{ID: kept.ID, To: "2027-01-04"})), "delete": e.Delete(ctx, binh, kept.ID),
		"their own": e.Delete(ctx, an, kept.ID), "add": second(e.Save(ctx, admin, Input{Person: an.ID, From: "2027-03-04", To: "2027-03-04", Part: Whole}))} {
		if !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("%s = %v", name, err)
		}
	}
	if x, err := e.Save(ctx, admin, Input{ID: kept.ID, To: "2027-01-04"}); err != nil || x.To != "2027-01-04" {
		t.Errorf("change = %+v %v", x, err)
	}
	e.must(e.Delete(ctx, admin, kept.ID))
	e.must(e.Delete(ctx, admin, also.ID))
	var notes, facts int
	e.must(e.db.QueryRow(`SELECT (SELECT count(*) FROM notifications), (SELECT count(*) FROM audit_log WHERE action = 'time_off_edit')`).Scan(&notes, &facts))
	if notes != 0 || len(e.pushed) != 0 || facts != 3 {
		t.Errorf("notes = %d %v, audited = %d", notes, e.pushed, facts)
	}
	if got := names(e.People(ctx, admin)); got != "adminfalse binhfalse" {
		t.Errorf("without days the administrator chooses from %s", got)
	}
}

func TestManyHolidaysStayFast(t *testing.T) {
	e := newEnv(t)
	ids := []int64{}
	for i := range 200 {
		ids = append(ids, e.user(fmt.Sprint("u", i)).ID)
	}
	an := auth.User{ID: ids[0]}
	e.off(an, an, "2027-06-05", "2027-06-05", Morning)
	_, err := e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i + 1 FROM n WHERE i < 299) INSERT INTO team_holidays(from_day, to_day, name) SELECT '2027-01-01', '2027-06-04', 'x' || i FROM n`)
	e.must(err)
	best := time.Hour
	for range 5 {
		start := time.Now()
		got, err := e.Away(ctx, nil, ids, "2027-01-01", "2028-02-04")
		best = min(best, time.Since(start))
		e.must(err)
		if len(got) != 200 || len(got[ids[0]]) != 156 || got[ids[0]]["2027-06-05"] != Morning || len(got[ids[1]]) != 155 {
			t.Fatalf("away = %d people, %d and %d days", len(got), len(got[ids[0]]), len(got[ids[1]]))
		}
	}
	t.Log("best of five:", best)
	if best > 100*time.Millisecond {
		t.Errorf("best of five = %v", best)
	}
}

func TestTeamDaysAreTheHolidaysAlone(t *testing.T) {
	e := newEnv(t)
	admin := e.user("admin")
	e.off(admin, admin, "2027-01-04", "2027-01-04", Whole)
	e.must(e.AddHoliday(ctx, admin, Holiday{From: "2026-12-30", To: "2027-01-01", Name: "Tết"}))
	if got, err := e.TeamDays(ctx, nil, "2026-12-31", "2027-01-05"); err != nil || got.text() != "12-31=3 01-01=3" {
		t.Errorf("team days = %v %v", got, err)
	}
	if _, err := e.TeamDays(ctx, nil, "2027-01-02", "2027-01-01"); !errors.Is(err, pages.ErrInvalid) {
		t.Errorf("a wrong range = %v", err)
	}
}
