package api

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/dailyreport"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
	"teampages/internal/timeoff"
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

type docPages struct {
	*pages.Service
	db *sql.DB
}

func (p docPages) Create(ctx context.Context, u auth.User, title string, files []pages.File) (pages.Page, error) {
	made, err := p.Service.Create(ctx, u, title, files)
	if err == nil {
		_, err = p.db.ExecContext(ctx, `UPDATE pages SET live_kind = ? WHERE id = ?`, doc.Kind.Name, made.ID)
	}
	return made, err
}

func reportService(d *sql.DB, ps *pages.Service, meets *teamevents.Service, off *timeoff.Service, notes *notify.Store, store *auth.Store) *dailyreport.Service {
	docs := live.NewServer(live.NewStore(d, time.Now), live.NewHub(), liveAccess{ps}, testCfg.SigningKey, []live.Kind{doc.Kind}, time.Now)
	return dailyreport.New(dailyreport.Deps{DB: d, Events: meets, TimeOff: off, Pages: docPages{ps, d}, Live: docs, Notify: notes, AdminEmail: store.AdminEmail(), Now: time.Now, Push: func([]notify.Note) {}})
}

func (e *env) askReports() {
	e.t.Helper()
	quiet := func([]notify.Note) {}
	meets := teamevents.New(teamevents.Deps{DB: e.db, Notify: e.notes, AdminEmail: e.store.AdminEmail(), Now: time.Now, Push: quiet})
	off := timeoff.New(timeoff.Deps{DB: e.db, AdminEmail: e.store.AdminEmail(), Now: time.Now, Notify: e.notes, Push: quiet})
	if err := reportService(e.db, e.ps, meets, off, e.notes, e.store).Run(context.Background()); err != nil {
		e.t.Fatal(err)
	}
}

func TestDailyReportsAPI(t *testing.T) {
	e := newEnv(t)
	a, b, c, admin := e.signIn("a@example.com"), e.signIn("b@example.com"), e.signIn("c@example.com"), e.signIn("admin@example.com")
	type body = map[string]any
	const root = "/api/v1/daily-reports"
	zone, day := noonZone()
	in := body{"title": "Họp nhanh", "timezone": zone, "time": "12:00", "weekdays": dailyreport.Weekdays(), "questions": []string{"Hôm qua?", "Hôm nay?"}, "people": []string{"b@example.com"}, "once": "k"}
	made := decode[dailyreport.JSON](t, a.do(http.MethodPost, root, in), http.StatusCreated)
	if again := decode[dailyreport.JSON](t, a.do(http.MethodPost, root, in), http.StatusCreated); again.ID != made.ID || !made.CanEdit || made.Day != nil || len(made.People) != 1 || made.Time != "12:00" {
		t.Fatalf("made = %+v, again %s", made, again.ID)
	}
	e.askReports()
	one := root + "/" + made.ID
	for who, n := range map[*client]int{&a: 1, &b: 1, &c: 0, &admin: 0} {
		if got := decode[dailyreport.Listing](t, who.do(http.MethodGet, root, nil), http.StatusOK); got.Items == nil || len(got.Items) != n || got.Partial {
			t.Errorf("user %d lists %+v", who.id, got)
		}
	}
	answer := body{"day": day, "version": 0, "answers": []string{"xong", ""}}
	for _, who := range []client{c, admin} {
		for _, x := range []struct {
			method, tail string
			in           any
		}{{http.MethodGet, "", nil}, {http.MethodGet, "?day=" + day, nil}, {http.MethodPatch, "", body{"title": "x"}}, {http.MethodPatch, "", body{"people": []string{"nobody@example.com"}}}, {http.MethodPatch, "", body{"timezone": "UTC"}},
			{http.MethodPut, "/answer", answer}, {http.MethodPost, "/stop", nil}, {http.MethodPost, "/document", body{"day": day}}} {
			hidden, none := who.do(x.method, one+x.tail, x.in), who.do(x.method, root+"/NOPE"+x.tail, x.in)
			if hidden.Code != http.StatusNotFound || hidden.Code != none.Code || hidden.Body.String() != none.Body.String() {
				t.Errorf("%s %s tells a hidden report (%d %s) from none (%d %s)", x.method, x.tail, hidden.Code, hidden.Body, none.Code, none.Body)
			}
		}
	}
	read := e.scopedKey("b@example.com", apikey.ScopeRead)
	for _, x := range []struct {
		who          client
		method, tail string
		in           any
		want         int
	}{
		{read, http.MethodGet, "", nil, http.StatusOK},
		{read, http.MethodPut, "/answer", answer, http.StatusForbidden},
		{read, http.MethodPost, "/document", body{"day": day}, http.StatusForbidden},
		{b, http.MethodGet, "?day=2001-01-01", nil, http.StatusNotFound},
		{b, http.MethodPut, "/answer", body{"day": day, "answers": []string{"một câu"}}, http.StatusBadRequest},
		{b, http.MethodPut, "/answer", answer, http.StatusNoContent},
		{b, http.MethodPut, "/answer", body{"day": day, "answers": []string{"đè", ""}}, http.StatusConflict},
		{b, http.MethodPatch, "", body{"title": "x"}, http.StatusForbidden},
		{b, http.MethodPost, "/stop", nil, http.StatusForbidden},
		{a, http.MethodPatch, "", body{"timezone": "UTC"}, http.StatusBadRequest},
		{a, http.MethodPatch, "", body{"title": "x", "version": 99}, http.StatusConflict},
		{a, http.MethodPatch, "", body{"questions": []string{"Mới?"}}, http.StatusOK},
	} {
		if w := x.who.do(x.method, one+x.tail, x.in); w.Code != x.want {
			t.Errorf("%s %s %v = %d, want %d: %s", x.method, x.tail, x.in, w.Code, x.want, w.Body)
		}
	}
	got := decode[dailyreport.JSON](t, a.do(http.MethodGet, one+"?day="+day, nil), http.StatusOK)
	if got.Day == nil || !got.Day.Open || len(got.Day.People) != 1 || !slices.Equal(got.Day.People[0].Answers, []string{"xong", ""}) || !slices.Equal(got.Later, []string{"Mới?"}) || len(got.Questions) != 2 {
		t.Errorf("the author reads %+v %+v", got, got.Day)
	}
	page := decode[struct{ ID, URL string }](t, b.do(http.MethodPost, one+"/document", body{"day": day, "week": true}), http.StatusCreated)
	if !strings.HasSuffix(page.URL, "/a/"+page.ID) || b.do(http.MethodGet, "/api/v1/pages/"+page.ID, nil).Code != http.StatusOK || a.do(http.MethodGet, "/api/v1/pages/"+page.ID, nil).Code != http.StatusNotFound {
		t.Errorf("document = %+v", page)
	}
	if w := a.do(http.MethodPost, one+"/stop", nil); w.Code != http.StatusNoContent {
		t.Errorf("stop = %d %s", w.Code, w.Body)
	}
	if log := admin.do(http.MethodGet, "/api/v1/notifications", nil).Body.String(); strings.Contains(log, "Họp nhanh") {
		t.Errorf("the administrator is told: %s", log)
	}
	guest := e.guestOf(a, "guest@example.com")
	if w := guest.do(http.MethodGet, root, nil); w.Code < 400 {
		t.Errorf("a guest lists reports: %d", w.Code)
	}
}
