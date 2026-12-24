package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func (e formEnv) handTo(from, to auth.User, id string) {
	e.t.Helper()
	req := pages.HandoverRequest{IDs: []string{id}, To: to.Email, Keep: pages.RoleNone}
	h, err := e.a.pages.PlanHandover(context.Background(), from, req)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Confirm = h.Hash
	if _, err := e.a.pages.HandOver(context.Background(), from, req); err != nil {
		e.t.Fatal(err)
	}
}

func (e formEnv) owned(u auth.User) int {
	e.t.Helper()
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM pages WHERE owner_id = ?`, u.ID).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestAFormHandedOverClosesToThePublicAndKeepsItsAnswers(t *testing.T) {
	e := newFormEnv(t)
	ctx := context.Background()
	if _, err := e.a.pages.EnablePublicLink(ctx, e.owner, e.page.ID); err != nil {
		t.Fatal(err)
	}
	gen, err := e.a.pages.PublicLinkGen(ctx, e.page.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.settings(`{"public":1}`)
	tok := e.publicTok(gen)
	if code, out := e.post(tok, e.answers("Lan", "Kỹ thuật"), "198.51.100.7"); code != http.StatusCreated {
		t.Fatalf("public answer before: %d %v", code, out)
	}
	sheetID := e.form().Sys.Sheet
	e.handTo(e.owner, e.viewer, e.page.ID)

	if code, _ := e.post(tok, e.answers("Minh", "Kỹ thuật"), "198.51.100.8"); code == http.StatusCreated {
		t.Error("an answer came in through the old owner's public link")
	}
	if e.form().Settings.Public != 0 || e.form().Sys.Sheet != sheetID || e.owned(e.viewer) != 2 {
		t.Errorf("form = %+v, the new owner has %d pages", e.form().Settings, e.owned(e.viewer))
	}
	if code, out := e.post(e.liveTok(e.owner.ID), e.answers("Cũ", "Kỹ thuật"), ""); code == http.StatusCreated {
		t.Errorf("the old owner without a role still answers: %v", out)
	}
	if code, out := e.post(e.liveTok(e.viewer.ID), e.answers("Hoa", "Kỹ thuật"), ""); code != http.StatusCreated {
		t.Fatalf("the new owner's answer: %d %v", code, out)
	}
	if rows := e.rows(); !strings.Contains(rows, "Lan") || !strings.Contains(rows, "Hoa") || strings.Contains(rows, "Minh") {
		t.Errorf("rows = %q", rows)
	}
	for u, want := range map[auth.User]string{e.owner: "đã được chuyển cho", e.viewer: "đã chuyển 2 trang cho bạn"} {
		sess := signIn(t, e.a.handler, e.a.store, e.key, u.Email)
		if body := sess.do("GET", "/activity", nil, "").Body.String(); !strings.Contains(body, want) || !strings.Contains(body, "liên kết công khai") {
			t.Errorf("%s's activity lacks %q", u.Email, want)
		}
	}
}

func TestSentFilesSurviveAHandoverWithHalfOfThePairInTheTrash(t *testing.T) {
	for _, trashed := range []string{"form", "sheet"} {
		t.Run(trashed+" in the trash", func(t *testing.T) {
			e := newFileEnv(t)
			id := e.sent(e.viewer, "cv.pdf", samplePDF)
			given, other := e.page.ID, e.sheetID()
			if trashed == "form" {
				given, other = other, given
			}
			e.ok(e.app().pages.Delete(e.ctx, e.owner, other))
			e.handTo(e.owner, e.a, given)
			if err := e.app().pages.Restore(e.ctx, e.owner, other, ""); err == nil {
				t.Error("the old owner took the other half back")
			}
			e.ok(e.app().pages.Restore(e.ctx, e.a, other, ""))
			for range 3 {
				e.age()
				e.sweep()
			}
			if code, body, _ := e.download(e.a, id); !e.onDisk(id) || code != http.StatusOK || body != samplePDF {
				t.Errorf("the new owner gets %d, file on disk: %v", code, e.onDisk(id))
			}
		})
	}
}

func TestAFormWithoutItsSheetKeepsItsFiles(t *testing.T) {
	e := newFileEnv(t)
	id := e.sent(e.viewer, "cv.pdf", samplePDF)
	e.exec(`DELETE FROM form_sheets`)
	for range 3 {
		e.age()
		e.sweep()
	}
	if !e.onDisk(id) {
		t.Error("a missing tie to the answer sheet deleted the file")
	}
}

func TestVisitorSwitchesOfAFormAreOffAfterAHandover(t *testing.T) {
	for name, c := range map[string]struct {
		settings string
		plain    bool
	}{
		"both":               {`{"public":1,"files":1}`, false},
		"files alone":        {`{"files":1}`, false},
		"plain page for now": {`{"public":1,"files":1}`, true},
	} {
		t.Run(name, func(t *testing.T) {
			e := newFormEnv(t)
			ctx := context.Background()
			e.settings(c.settings)
			if c.plain {
				if _, err := e.a.pages.NewVersion(ctx, e.owner, e.page.ID, 1, []pages.File{{Path: "index.html", Data: []byte("tạm")}}, nil); err != nil {
					t.Fatal(err)
				}
			}
			e.handTo(e.owner, e.viewer, e.page.ID)
			if c.plain {
				if _, err := e.a.pages.NewVersion(ctx, e.viewer, e.page.ID, 2, templates.Shell(form.Kind.Name, "Khảo sát", nil), nil); err != nil {
					t.Fatal(err)
				}
			}
			if s := e.form().Settings; s.Public != 0 || s.Files != 0 {
				t.Errorf("public = %d, files = %d", s.Public, s.Files)
			}
		})
	}
}

func TestLateApprovalStepsOfTheOldOwnerAreRefused(t *testing.T) {
	e := newFileEnv(t)
	e.exec(fmt.Sprintf(`CREATE TRIGGER late AFTER UPDATE ON live_records WHEN NEW.coll = 'sys' BEGIN UPDATE pages SET owner_id = %d; END`, e.viewer.ID))
	err := e.app().forms.SetFlow(e.ctx, e.owner, e.page.ID, form.Flow{Steps: []form.Step{step(form.ModeAny, e.a)}})
	e.fails(err, pages.ErrForbidden)
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM form_flows`).Scan(&n); err != nil || n != 0 || e.form().Sys.Steps != 0 {
		t.Errorf("%d flows, the form shows %d steps, %v", n, e.form().Sys.Steps, err)
	}
}

func TestLateReplacementOfAnApproverByTheOldOwnerIsRefused(t *testing.T) {
	e := newFileEnv(t)
	e.flow(false, step(form.ModeAll, e.a, e.b))
	c := e.member("c@example.com")
	forms := form.NewService(e.db, e.app().pages, e.app().store, e.app().liveSrv, e.app().live, nil, time.Now)
	code, out := e.post(e.liveTok(e.viewer.ID), e.body(fmt.Sprintf(`"cv":[%q]`, e.stored(e.viewer, "cv", "cv.pdf", samplePDF))), "")
	if code != http.StatusCreated {
		t.Fatalf("submit = %d %v", code, out)
	}
	id := int64(out["approval"].(float64))
	e.ok(e.app().pages.RemoveShare(e.ctx, e.owner, e.page.ID, e.b.Email))
	places := func(tx *sql.Tx) (n int) {
		e.ok(tx.QueryRow(`SELECT count(*) FROM form_request_approvers WHERE user_id = ?`, c.ID).Scan(&n))
		return n
	}
	begin := func() *sql.Tx {
		tx, err := e.db.Begin()
		e.ok(err)
		return tx
	}
	waited := func(since int64) {
		for deadline := time.Now().Add(50 * time.Millisecond); e.db.Stats().WaitCount == since && time.Now().Before(deadline); {
			time.Sleep(50 * time.Microsecond)
		}
	}
	for queriesBefore := range 16 {
		e.exec(`UPDATE pages SET owner_id = ?`, e.owner.ID)
		e.exec(`UPDATE form_request_approvers SET user_id = ? WHERE user_id = ?`, e.b.ID, c.ID)
		held, since := begin(), e.db.Stats().WaitCount
		replaced := make(chan error, 1)
		go func() {
			_, err := forms.Replace(e.ctx, e.owner, id, 1, e.b.ID, c.ID)
			replaced <- err
		}()
		waited(since)
		for range queriesBefore {
			next, since := make(chan *sql.Tx, 1), e.db.Stats().WaitCount
			go func() { next <- begin() }()
			waited(since)
			since = e.db.Stats().WaitCount
			e.ok(held.Rollback())
			held = <-next
			waited(since)
		}
		before := places(held)
		_, err := held.Exec(`UPDATE pages SET owner_id = ?`, e.viewer.ID)
		e.ok(err)
		e.ok(held.Commit())
		err = <-replaced
		held = begin()
		if after := places(held); after != before || before == 0 && err == nil {
			t.Errorf("handed over after %d queries: %d places then, %d now, %v", queriesBefore, before, after, err)
		}
		e.ok(held.Rollback())
	}
}

func TestAnAnswerSheetMadeDuringAHandoverIsNotTiedToTheForm(t *testing.T) {
	e := newFormEnv(t)
	ctx := context.Background()
	if _, err := e.db.Exec(`DELETE FROM form_sheets`); err != nil {
		t.Fatal(err)
	}
	late := form.NewService(e.db, e.a.pages, e.a.store, e.a.liveSrv, e.a.live, func(title string) []pages.File {
		e.handTo(e.owner, e.viewer, e.page.ID)
		return templates.Shell(sheet.Kind.Name, title, nil)
	}, time.Now)
	late.PageChanged(ctx, e.page.ID)
	var n int
	if err := e.db.QueryRow(`SELECT count(*) FROM form_sheets f JOIN pages a ON a.id = f.form_id JOIN pages b ON b.id = f.sheet_id WHERE a.owner_id <> b.owner_id`).Scan(&n); err != nil || n != 0 {
		t.Errorf("the new owner's answers go to the old owner's sheet: %d %v", n, err)
	}
	if e.owned(e.viewer) != 1 {
		t.Errorf("the new owner has %d pages", e.owned(e.viewer))
	}
}

func TestADashboardHandedOverStopsShowingItsDataPublicly(t *testing.T) {
	e := newFormEnv(t)
	ctx := context.Background()
	p, err := e.a.pages.Create(ctx, e.owner, "Số liệu", templates.Shell(dashboard.Kind.Name, "Số liệu", nil))
	if err != nil {
		t.Fatal(err)
	}
	set := func(ops ...live.Op) error {
		_, err := e.a.liveSrv.Update(ctx, e.owner.ID, p.ID, dashboard.Kind.Name, 5, func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
		return err
	}
	public := live.Op{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":1}`)}
	if err := set(public); err != nil {
		t.Fatal(err)
	}
	e.handTo(e.owner, e.viewer, p.ID)
	if dashboard.Load(e.snapshot(p.ID)).Public {
		t.Error("the dashboard still shows its data publicly")
	}
	if err := set(public); err == nil {
		t.Error("the old owner turned public data on again")
	}
}
