package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/form"
)

func TestAResponseSentAgainIsStoredOnce(t *testing.T) {
	e := newApprovalEnv(t)
	bus, told := &events.Bus{}, 0
	bus.Subscribe(func(events.Event) { told++ })
	e.app().liveSrv.OnFormSubmit(formEvents(bus, e.app().forms.Submit))
	tok, body := e.liveTok(e.viewer.ID), withID(sendID, e.answers("Nguyễn An", "Kỹ thuật"))
	first, said := e.post(tok, body, "")
	again, repeated := e.post(tok, body, "")
	if first != http.StatusCreated || again != http.StatusOK || said["confirm"] == nil || said["confirm"] != repeated["confirm"] {
		t.Errorf("sent %d %v, again %d %v", first, said, again, repeated)
	}
	e.settings(`{"closed":1}`)
	if code, _ := e.post(tok, body, ""); code != http.StatusOK {
		t.Errorf("again after the form closed = %d", code)
	}
	e.settings(`{"closed":null}`)
	if code, _ := e.post(tok, withID(sendID, e.answers("Trần Bình", "Kỹ thuật")), ""); code != http.StatusConflict {
		t.Errorf("other answers under the same id = %d", code)
	}
	if code, _ := e.post(e.liveTok(e.a.ID), body, ""); code != http.StatusCreated {
		t.Errorf("someone else with the same id = %d", code)
	}
	if n := strings.Count(e.rows(), "Nguyễn An"); n != 2 || told != 2 || e.form().Sys.Count != 2 {
		t.Errorf("%d rows, %d events, count %d, want 2 of each:\n%s", n, told, e.form().Sys.Count, e.rows())
	}
}

func TestAResponseWhoseSenderLeftIsStillKnownWhenSentAgain(t *testing.T) {
	e := newApprovalEnv(t)
	gone, leave := context.WithCancel(e.ctx)
	by := live.Submitter{UserID: e.viewer.ID, Shell: true, SentID: sendID}
	raw := map[string]json.RawMessage{e.field("Họ và tên"): json.RawMessage(`"An"`), e.field("Bạn làm ở bộ phận nào?"): json.RawMessage(`"Kỹ thuật"`)}
	if code, _ := e.app().forms.Submit(gone, e.page.ID, by, raw); code != http.StatusCreated {
		t.Fatalf("first = %d", code)
	}
	leave()
	if code, _ := e.app().forms.Submit(gone, e.page.ID, by, raw); code == http.StatusCreated {
		t.Errorf("a cancelled repeat = %d", code)
	}
	if code, _ := e.app().forms.Submit(e.ctx, e.page.ID, by, raw); code != http.StatusOK {
		t.Errorf("repeat = %d", code)
	}
	if n := strings.Count(e.rows(), "An|"); n != 1 {
		t.Errorf("%d rows:\n%s", n, e.rows())
	}
}

func TestAnApprovalRequestSentAgainIsTheSameRequest(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	tok, body := e.liveTok(e.viewer.ID), withID(sendID, e.answers("Nguyễn An", "Kỹ thuật"))
	first, said := e.post(tok, body, "")
	asked := e.notes(e.a, "approval")
	again, repeated := e.post(tok, body, "")
	if first != http.StatusCreated || again != http.StatusOK || said["approval"] == nil || said["approval"] != repeated["approval"] {
		t.Errorf("sent %d %v, again %d %v", first, said, again, repeated)
	}
	var n int
	e.ok(e.db.QueryRow(`SELECT count(*) FROM form_requests`).Scan(&n))
	if n != 1 || e.notes(e.a, "approval") != asked {
		t.Errorf("%d requests, notes %d then %d", n, asked, e.notes(e.a, "approval"))
	}
}

func TestAResponseFromAPageWithItsOwnCodeIsStoredOnceToo(t *testing.T) {
	e := newApprovalEnv(t)
	by := live.Submitter{UserID: e.viewer.ID, SentID: sendID}
	raw := map[string]json.RawMessage{e.field("Họ và tên"): json.RawMessage(`"An"`), e.field("Bạn làm ở bộ phận nào?"): json.RawMessage(`"Kỹ thuật"`)}
	for i, want := range []int{http.StatusCreated, http.StatusOK} {
		if code, _ := e.app().forms.Submit(e.ctx, e.page.ID, by, raw); code != want {
			t.Errorf("send %d = %d, want %d", i+1, code, want)
		}
	}
	if n := strings.Count(e.rows(), "An|"); n != 1 {
		t.Errorf("%d rows:\n%s", n, e.rows())
	}
	e.flow(false, step(form.ModeAny, e.a))
	asked := live.Submitter{UserID: e.viewer.ID, Shell: true, SentID: "ffffffffffffffffffffffffffffffff"}
	if code, _ := e.app().forms.Submit(e.ctx, e.page.ID, asked, raw); code != http.StatusCreated {
		t.Fatalf("request = %d", code)
	}
	asked.Shell = false
	if code, body := e.app().forms.Submit(e.ctx, e.page.ID, asked, raw); code == http.StatusOK {
		t.Errorf("a page with its own code is told of a request: %v", body)
	}
}

func TestARequestRefusedByALockedSheetCanBeSentAgain(t *testing.T) {
	e := newApprovalEnv(t)
	e.flow(false, step(form.ModeAny, e.a))
	tok, body := e.liveTok(e.viewer.ID), withID(sendID, e.answers("Nguyễn An", "Kỹ thuật"))
	var sheetID string
	e.ok(e.db.QueryRow(`SELECT sheet_id FROM form_sheets WHERE form_id = ?`, e.page.ID).Scan(&sheetID))
	_, err := e.db.Exec(`CREATE TRIGGER lock_meanwhile AFTER INSERT ON form_requests BEGIN UPDATE pages SET locked_at = 1 WHERE id = '` + sheetID + `'; END`)
	e.ok(err)
	code, said := e.post(tok, body, "")
	var requests, sent int
	e.ok(e.db.QueryRow(`SELECT (SELECT count(*) FROM form_requests), (SELECT count(*) FROM form_sent)`).Scan(&requests, &sent))
	if code != http.StatusForbidden || requests != 0 || sent != 0 || e.notes(e.a, "approval") != 0 {
		t.Errorf("sent = %d %v, %d requests, %d remembered, %d notes", code, said, requests, sent, e.notes(e.a, "approval"))
	}
	_, err = e.db.Exec(`DROP TRIGGER lock_meanwhile`)
	e.ok(err)
	e.ok(e.app().pages.Unlock(e.ctx, e.owner, sheetID))
	if code, said := e.post(tok, body, ""); code != http.StatusCreated || strings.Count(e.rows(), "Nguyễn An") != 1 || e.notes(e.a, "approval") != 1 {
		t.Errorf("again = %d %v, notes %d, rows:\n%s", code, said, e.notes(e.a, "approval"), e.rows())
	}
}
