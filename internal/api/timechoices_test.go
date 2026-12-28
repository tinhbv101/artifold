package api

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/teamevents"
	"teampages/internal/timechoice"
)

func TestTimeChoicesAPI(t *testing.T) {
	e := newEnv(t)
	a, b, c, d := e.signIn("a@example.com"), e.signIn("b@example.com"), e.signIn("c@example.com"), e.signIn("d@example.com")
	type body = map[string]any
	date := time.Now().UTC().AddDate(0, 0, 7).Format(time.DateOnly)
	const root = "/api/v1/time-choices"
	made := decode[timechoice.JSON](t, a.do(http.MethodPost, root, body{"title": "Họp", "timezone": "Asia/Ho_Chi_Minh", "minutes": 30, "starts": []string{date + "T10:00", date + "T09:00"},
		"people": []string{"b@example.com", "c@example.com"}, "private": true}), http.StatusCreated)
	if made.State != timechoice.Open || made.Slots[0].Start != date+"T09:00:00+07:00" || made.Slots[0].End != date+"T09:30:00+07:00" || !made.CanDecide || made.Asked || len(made.People) != 2 || made.Total != 2 {
		t.Fatalf("made = %+v", made)
	}
	twice := body{"title": "Hai lần", "timezone": "UTC", "minutes": 30, "starts": []string{date + "T10:00", date + "T09:00"}, "people": []string{"d@example.com"}, "once": "k1"}
	if x, y := decode[timechoice.JSON](t, c.do(http.MethodPost, root, twice), http.StatusCreated), decode[timechoice.JSON](t, c.do(http.MethodPost, root, twice), http.StatusCreated); x.ID != y.ID {
		t.Errorf("asked twice = %s %s", x.ID, y.ID)
	}
	one := root + "/" + made.ID
	before := a.do(http.MethodGet, one, nil).Body.String()
	if w := b.do(http.MethodPost, "/api/v1/events", body{"title": "Khám bệnh", "private": true, "start": date + "T09:10", "end": date + "T09:20", "timezone": "Asia/Ho_Chi_Minh"}); w.Code != http.StatusCreated {
		t.Fatal(w.Body)
	}
	if after := a.do(http.MethodGet, one, nil).Body.String(); after != before {
		t.Errorf("the author learns of an event:\n%s\n%s", before, after)
	}
	if other := c.do(http.MethodGet, one, nil).Body.String(); strings.Contains(other, "taken") || strings.Contains(other, "busy") {
		t.Errorf("another person learns of an event: %s", other)
	}
	if got := decode[timechoice.JSON](t, b.do(http.MethodGet, one, nil), http.StatusOK); got.Slots[0].Taken != timechoice.Busy || got.Slots[1].Taken != "" {
		t.Errorf("own marks = %+v", got.Slots)
	}
	yes := body{"answers": []body{{"slot": 1, "answer": "yes"}, {"slot": 2, "answer": "maybe"}}}
	for who, n := range map[*client]int{&a: 1, &b: 1, &d: 1} {
		if got := decode[timechoice.Listing](t, who.do(http.MethodGet, root, nil), http.StatusOK); got.Items == nil || len(got.Items) != n || got.Partial {
			t.Errorf("user %d lists %+v", who.id, got)
		}
	}
	for _, x := range []struct {
		who          client
		method, tail string
		in           any
	}{{d, http.MethodGet, "", nil}, {d, http.MethodPut, "/answer", yes}, {d, http.MethodPost, "/decide", body{"slot": 1}}, {d, http.MethodPost, "/close", nil}} {
		hidden, none := x.who.do(x.method, one+x.tail, x.in), x.who.do(x.method, root+"/NOPE"+x.tail, x.in)
		if hidden.Code != http.StatusNotFound || hidden.Code != none.Code || hidden.Body.String() != none.Body.String() {
			t.Errorf("%s %s tells a hidden question (%d %s) from none (%d %s)", x.method, x.tail, hidden.Code, hidden.Body, none.Code, none.Body)
		}
	}
	for _, x := range []struct {
		who          client
		method, tail string
		in           any
		want         int
	}{
		{b, http.MethodPut, "/answer", body{"answers": []body{{"slot": 1, "answer": "yes"}}}, http.StatusBadRequest},
		{b, http.MethodPut, "/answer", yes, http.StatusNoContent},
		{a, http.MethodPut, "/answer", yes, http.StatusForbidden},
		{b, http.MethodPost, "/decide", body{"slot": 1}, http.StatusForbidden},
		{b, http.MethodPost, "/close", nil, http.StatusForbidden},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodGet, "", nil, http.StatusOK},
		{e.scopedKey("a@example.com", apikey.ScopeRead), http.MethodPost, "/decide", body{"slot": 1}, http.StatusForbidden},
		{a, http.MethodPost, "/decide", body{"slot": 3}, http.StatusBadRequest},
		{a, http.MethodPost, "/decide", body{"slot": 1}, http.StatusOK},
		{a, http.MethodPost, "/decide", body{"slot": 2}, http.StatusBadRequest},
		{a, http.MethodPost, "/close", nil, http.StatusBadRequest},
		{b, http.MethodPut, "/answer", yes, http.StatusBadRequest},
	} {
		if w := x.who.do(x.method, one+x.tail, x.in); w.Code != x.want {
			t.Errorf("%s %s = %d, want %d: %s", x.method, x.tail, w.Code, x.want, w.Body)
		}
	}
	again := decode[timechoice.JSON](t, a.do(http.MethodPost, one+"/decide", body{"slot": 1}), http.StatusOK)
	ev := decode[teamevents.JSON](t, b.do(http.MethodGet, "/api/v1/events/"+again.EventID, nil), http.StatusOK)
	if again.State != timechoice.Decided || again.Chosen != 1 || ev.Start != made.Slots[0].Start || !ev.Private || len(ev.People) != 3 {
		t.Errorf("event = %+v of %+v", ev, again)
	}
	guest := e.guestOf(a, "guest@example.com")
	if w := guest.do(http.MethodGet, root, nil); w.Code < 400 {
		t.Errorf("a guest lists questions: %d", w.Code)
	}
}
