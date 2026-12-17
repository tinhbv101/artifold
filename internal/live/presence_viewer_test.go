package live

import (
	"encoding/json"
	"testing"
)

func TestViewerPresenceForwardsLaserOnly(t *testing.T) {
	e := newHTTPEnv(t)
	owner, _ := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	_, vh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)

	if status, _ := e.post(t, vh.LiveToken, "presence", `{"client":"`+vh.Me.Client+`","cursor":{"x":9,"y":9},"selection":["a"]}`); status != 204 {
		t.Errorf("viewer cursor presence = %d", status)
	}
	body := `{"client":"` + vh.Me.Client + `","cursor":{"x":9,"y":9},"selection":["a"],"laser":[{"x":3,"y":4}]}`
	if status, _ := e.post(t, vh.LiveToken, "presence", body); status != 204 {
		t.Fatalf("viewer laser = %d", status)
	}
	raw := owner.next(t, "presence")
	var p presenceMsg
	must(t, json.Unmarshal(raw, &p))
	if p.Client != vh.Me.Client || p.Cursor != nil || len(p.Selection) != 0 || len(p.Laser) != 1 || p.Laser[0].X != 3 {
		t.Errorf("viewer presence = %s", raw)
	}
	for i := 1; i < presencePerSecond-1; i++ {
		if status, _ := e.post(t, vh.LiveToken, "presence", body); status != 204 {
			t.Fatalf("viewer laser %d = %d", i, status)
		}
	}
	if status, _ := e.post(t, vh.LiveToken, "presence", body); status != 429 {
		t.Errorf("viewer throttle = %d", status)
	}
}

func TestViewerLeavingSendsGone(t *testing.T) {
	e := newHTTPEnv(t)
	owner, _ := e.stream(t, e.memberTok(e.page.ID, e.owner.ID), 0)
	v, vh := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	if status, _ := e.post(t, vh.LiveToken, "presence", `{"client":"`+vh.Me.Client+`","laser":[{"x":1,"y":1}]}`); status != 204 {
		t.Fatalf("viewer laser = %d", status)
	}
	owner.next(t, "presence")
	v.cancel()
	var p presenceMsg
	must(t, json.Unmarshal(owner.next(t, "presence"), &p))
	if !p.Gone || p.Client != vh.Me.Client {
		t.Errorf("viewer exit = %+v", p)
	}
}
