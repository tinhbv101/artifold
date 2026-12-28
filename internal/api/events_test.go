package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
)

func TestEventsAPI(t *testing.T) {
	e := newEnv(t)
	a, b, c := e.signIn("a@example.com"), e.signIn("b@example.com"), e.signIn("c@example.com")
	type body = map[string]any
	day := time.Now().UTC().AddDate(0, 0, 7)
	date := day.Format(time.DateOnly)
	made := decode[teamevents.JSON](t, a.do(http.MethodPost, "/api/v1/events", body{"title": "Họp", "start": date + "T09:00", "end": date + "T10:00", "timezone": "Asia/Ho_Chi_Minh",
		"private": true, "people": []string{"b@example.com"}, "repeat": body{"every": "weekly", "times": 3}, "remind_minutes": 10}), http.StatusCreated)
	if made.Day != date || made.Start != date+"T09:00:00+07:00" || !made.CanEdit || made.Answer != "yes" || len(made.People) != 2 || made.Repeat.Times != 3 {
		t.Fatalf("made = %+v", made)
	}
	one := "/api/v1/events/" + made.ID
	list := "/api/v1/events?timezone=Asia/Ho_Chi_Minh&from=" + date + "&to=" + day.AddDate(0, 0, 30).Format(time.DateOnly)
	for who, n := range map[*client]int{&a: 3, &b: 3, &c: 0} {
		if got := decode[teamevents.Listing](t, who.do(http.MethodGet, list, nil), http.StatusOK); got.Items == nil || len(got.Items) != n || got.Partial {
			t.Errorf("user %d lists %+v, want %d", who.id, got, n)
		}
	}
	guest := e.guestOf(a, "guest@example.com")
	next := day.AddDate(0, 0, 7).Format(time.DateOnly)
	for _, x := range []struct {
		who    client
		method string
		path   string
		in     any
		want   int
	}{
		{b, http.MethodPatch, one, body{"title": "x", "day": date, "scope": "following"}, http.StatusForbidden},
		{b, http.MethodDelete, one + "?scope=following&day=" + date, nil, http.StatusForbidden},
		{b, http.MethodPut, one + "/answer", body{"answer": "maybe"}, http.StatusNoContent},
		{b, http.MethodPut, one + "/answer", body{"answer": "x"}, http.StatusBadRequest},
		{a, http.MethodPatch, one, body{"title": "x"}, http.StatusBadRequest},
		{a, http.MethodPatch, one, body{"day": next, "scope": "one", "start": next + "T11:00"}, http.StatusOK},
		{a, http.MethodDelete, one + "?scope=one&day=" + date, nil, http.StatusNoContent},
		{a, http.MethodGet, one + "?day=" + date, nil, http.StatusNotFound},
		{a, http.MethodGet, one + "?day=" + next, nil, http.StatusOK},
		{a, http.MethodGet, "/api/v1/events", nil, http.StatusBadRequest},
		{a, http.MethodPost, "/api/v1/events", body{"title": "x", "start": date + "T09:00", "end": date + "T10:00", "timezone": "UTC", "people": []string{"guest@example.com"}}, http.StatusBadRequest},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodGet, list, nil, http.StatusOK},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodDelete, one, nil, http.StatusForbidden},
	} {
		if w := x.who.do(x.method, x.path, x.in); w.Code != x.want {
			t.Errorf("%s %s = %d, want %d: %s", x.method, x.path, w.Code, x.want, w.Body)
		}
	}
	for _, x := range []struct {
		method, tail string
		in           any
	}{{http.MethodGet, "", nil}, {http.MethodPatch, "", body{"title": "x", "people": []string{"nobody@example.com"}}}, {http.MethodDelete, "", nil}, {http.MethodPut, "/answer", body{"answer": "yes"}}} {
		hidden, none := c.do(x.method, one+x.tail, x.in), c.do(x.method, "/api/v1/events/NOPE"+x.tail, x.in)
		if hidden.Code != http.StatusNotFound || hidden.Code != none.Code || hidden.Body.String() != none.Body.String() {
			t.Errorf("%s tells a hidden event (%d %s) from none (%d %s)", x.method, hidden.Code, hidden.Body, none.Code, none.Body)
		}
	}
	if w := guest.do(http.MethodGet, list, nil); w.Code < 400 {
		t.Errorf("a guest lists events: %d %s", w.Code, w.Body)
	}
}

func (e *env) guestOf(host client, email string) client {
	e.t.Helper()
	ctx := context.Background()
	owner, err := e.store.UserByID(ctx, host.id)
	if err != nil {
		e.t.Fatal(err)
	}
	p, err := e.ps.Create(ctx, owner, "Trang", []pages.File{{Path: "index.html", Data: []byte("x")}})
	if err == nil {
		err = e.ps.InviteGuest(ctx, owner, p.ID, email, "view", time.Now().Add(time.Hour))
	}
	if err != nil {
		e.t.Fatal(err)
	}
	u, err := e.store.UpsertUser(ctx, email, "Khách", "")
	if err != nil {
		e.t.Fatal(err)
	}
	tok, err := e.store.CreateSession(ctx, u.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return client{e, u.ID, tok}
}

func TestAppsGetAnEventNoteTheyCanShow(t *testing.T) {
	e := newEnv(t)
	a, b := e.signIn("a@example.com"), e.signIn("b@example.com")
	date := time.Now().UTC().AddDate(0, 0, 7)
	in := map[string]any{"title": "Họp", "start": date.Format(time.DateOnly), "end": date.Format(time.DateOnly), "all_day": true, "timezone": "UTC", "people": []string{"b@example.com"}}
	if w := a.do(http.MethodPost, "/api/v1/events", in); w.Code != http.StatusCreated {
		t.Fatal(w.Body)
	}
	w := b.do(http.MethodGet, "/api/v1/notifications", nil)
	raw := w.Body.String()
	got := decode[notesBody](t, w, http.StatusOK)
	want := fmt.Sprintf("pName a@example.com mời bạn dự “Họp”, %s", date.Format("02/01/2006"))
	if len(got.Items) != 1 || got.Items[0].Kind != notify.KindAutomation || got.Items[0].PageID != "" || got.Items[0].Ref != want || strings.Contains(raw, `"event"`) {
		t.Errorf("notes = %s", raw)
	}
	work := decode[map[string]any](t, b.do(http.MethodGet, "/api/v1/my-work", nil), http.StatusOK)
	if _, ok := work["events"].([]any); !ok || len(work["items"].([]any)) != 0 {
		t.Errorf("my work = %+v", work)
	}
}
