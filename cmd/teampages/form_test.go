package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type formEnv struct {
	t      *testing.T
	a      app
	key    []byte
	db     *sql.DB
	owner  auth.User
	viewer auth.User
	page   pages.Page
}

func newFormEnv(t *testing.T) formEnv {
	t.Helper()
	a, cfg := newTestApp(t)
	ctx := context.Background()
	owner, viewer := mustUser(t, a, "owner@example.com"), mustUser(t, a, "viewer@example.com")
	files, err := templates.Files("bieu-mau-khao-sat")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(ctx, owner, "Khảo sát", files)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.pages.SetShare(ctx, owner, p.ID, viewer.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	d, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return formEnv{t, a, cfg.SigningKey, d, owner, viewer, p}
}

func (e formEnv) snapshot(id string) []live.Record {
	e.t.Helper()
	_, recs, err := e.a.live.Snapshot(context.Background(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return recs
}

func (e formEnv) form() *form.Form { return form.Load(e.snapshot(e.page.ID)) }

func (e formEnv) field(label string) string {
	e.t.Helper()
	for _, f := range e.form().Fields {
		if f.Label == label {
			return f.ID
		}
	}
	e.t.Fatalf("no field %q", label)
	return ""
}

func (e formEnv) rows() string {
	e.t.Helper()
	res, err := sheet.Read(context.Background(), sheet.Load(e.snapshot(e.form().Sys.Sheet)), "", "", time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	var out []string
	row := ""
	for _, c := range res.Cells {
		if strings.HasPrefix(c.A1, "A") && c.A1 != "A1" {
			out = append(out, row)
			row = ""
		}
		if c.Value != nil && !strings.HasPrefix(c.A1, "A") {
			row += fmt.Sprint(c.Value) + "|"
		}
	}
	return strings.Join(append(out, row), "\n")
}

func (e formEnv) post(tok, body string, ip string) (int, map[string]any) {
	e.t.Helper()
	req := httptest.NewRequest(http.MethodPost, "http://"+contentHost+"/t/"+tok+"/_live/form-submit", strings.NewReader(body))
	if ip != "" {
		req.RemoteAddr = ip + ":1234"
	}
	rr := httptest.NewRecorder()
	e.a.handler.ServeHTTP(rr, req)
	var out map[string]any
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return rr.Code, out
}

func (e formEnv) liveTok(uid int64) string {
	return content.SignLive(e.key, content.LiveToken{PageID: e.page.ID, UserID: uid, Exp: time.Now().Add(time.Hour)})
}

func (e formEnv) publicTok(gen int64) string {
	return content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: time.Now().Add(time.Hour), Public: true, LinkGen: gen})
}

func (e formEnv) settings(fields string) {
	e.t.Helper()
	_, err := e.a.liveSrv.Update(context.Background(), e.owner.ID, e.page.ID, form.Kind.Name, 5, func(int64, []live.Record) ([]live.Op, error) {
		var f map[string]json.RawMessage
		if err := json.Unmarshal([]byte(fields), &f); err != nil {
			return nil, err
		}
		return []live.Op{{Op: "patch", Coll: "settings", ID: "form", Fields: f}}, nil
	})
	if err != nil {
		e.t.Fatal(err)
	}
}

func (e formEnv) answers(name, team string) string {
	return fmt.Sprintf(`{"answers":{%q:%q,%q:%q}}`, e.field("Họ và tên"), name, e.field("Bạn làm ở bộ phận nào?"), team)
}

func TestFormCreatesLinkedSheetAndTakesMemberResponses(t *testing.T) {
	e := newFormEnv(t)
	f := e.form()
	if f.Sys.Sheet == "" {
		t.Fatal("no linked sheet after creating the form")
	}
	sp, err := e.a.pages.Get(context.Background(), e.owner, f.Sys.Sheet)
	if err != nil || sp.OwnerID != e.owner.ID || sp.LiveKind != sheet.Kind.Name {
		t.Fatalf("sheet page = %+v, %v", sp, err)
	}
	var formID string
	if err := e.db.QueryRow(`SELECT form_id FROM form_sheets WHERE sheet_id = ?`, f.Sys.Sheet).Scan(&formID); err != nil || formID != e.page.ID {
		t.Fatalf("reverse link = %q, %v", formID, err)
	}
	if got := e.rows(); !strings.HasPrefix(got, "Người gửi|Họ và tên|") {
		t.Fatalf("header = %q", got)
	}

	code, out := e.post(e.liveTok(e.viewer.ID), e.answers("=1+1", "Kỹ thuật"), "")
	if code != http.StatusCreated || out["confirm"] == "" {
		t.Fatalf("member submit = %d %v", code, out)
	}
	if got := e.rows(); !strings.Contains(got, "\nviewer@example.com|=1+1|Kỹ thuật|") {
		t.Fatalf("rows = %q", got)
	}
	if n := e.form().Sys.Count; n != 1 {
		t.Errorf("count = %d", n)
	}

	code, out = e.post(e.liveTok(e.viewer.ID), e.answers("", "Bán hàng"), "")
	fields, _ := out["fields"].(map[string]any)
	if code != http.StatusBadRequest || fields[e.field("Họ và tên")] == nil || fields[e.field("Bạn làm ở bộ phận nào?")] == nil {
		t.Fatalf("invalid submit = %d %v", code, out)
	}
	viewOnly := content.Sign(e.key, content.Token{PageID: e.page.ID, Version: 1, Exp: time.Now().Add(time.Hour), UserID: e.viewer.ID, View: true})
	if code, _ := e.post(viewOnly, e.answers("Nhúng", "Kỹ thuật"), ""); code != http.StatusForbidden {
		t.Errorf("view-only member token submitted: %d", code)
	}
	stranger := mustUser(t, e.a, "stranger@example.com")
	if code, _ := e.post(e.liveTok(stranger.ID), e.answers("X", "Kỹ thuật"), ""); code != http.StatusForbidden {
		t.Errorf("non-member submit = %d", code)
	}
	if _, err := e.a.liveSrv.Update(context.Background(), e.owner.ID, e.page.ID, form.Kind.Name, 5, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "patch", Coll: "sys", ID: "form", Fields: map[string]json.RawMessage{"count": json.RawMessage("0")}}}, nil
	}); err == nil {
		t.Error("owner rewrote the response counter")
	}

	e.settings(`{"closed":1}`)
	if code, out := e.post(e.liveTok(e.viewer.ID), e.answers("An", "Kỹ thuật"), ""); code != http.StatusForbidden || !strings.Contains(fmt.Sprint(out["error"]), "đóng") {
		t.Errorf("closed submit = %d %v", code, out)
	}
	e.settings(`{"closed":null}`)
	if code, _ := e.post(e.liveTok(e.viewer.ID), e.answers("An", "Kỹ thuật"), ""); code != http.StatusCreated {
		t.Errorf("reopened submit = %d", code)
	}
}

func TestFormPublicResponsesStayAnonymous(t *testing.T) {
	e := newFormEnv(t)
	ctx := context.Background()
	if _, err := e.a.pages.EnablePublicLink(ctx, e.owner, e.page.ID); err != nil {
		t.Fatal(err)
	}
	gen, err := e.a.pages.PublicLinkGen(ctx, e.page.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.settings(`{"public":null}`)
	if code, out := e.post(e.publicTok(gen), e.answers("Khách 1", "Kỹ thuật"), "192.0.2.5"); code != http.StatusForbidden {
		t.Fatalf("public submit with public responses off = %d %v", code, out)
	}
	e.settings(`{"public":1}`)
	if code, out := e.post(e.publicTok(gen), e.answers("Khách 1", "Kỹ thuật"), "192.0.2.1"); code != http.StatusCreated {
		t.Fatalf("public submit = %d %v", code, out)
	}
	if got := e.rows(); !strings.Contains(got, "\nKhách|Khách 1|Kỹ thuật|") || strings.Contains(got, "192.0.2.1") {
		t.Fatalf("rows = %q", got)
	}
	for i := 2; i <= 5; i++ {
		if code, out := e.post(e.publicTok(gen), e.answers(fmt.Sprint("K", i), "Kỹ thuật"), "192.0.2.1"); code != http.StatusCreated {
			t.Fatalf("submit %d = %d %v", i, code, out)
		}
	}
	if code, _ := e.post(e.publicTok(gen), e.answers("K6", "Kỹ thuật"), "192.0.2.1"); code != http.StatusTooManyRequests {
		t.Errorf("6th submit in a minute from one IP = %d", code)
	}
	if code, _ := e.post(e.publicTok(gen), e.answers("K6", "Kỹ thuật"), "192.0.2.9"); code != http.StatusCreated {
		t.Errorf("another IP = %d", code)
	}
	if err := e.a.pages.SetPublicLinkOptions(ctx, e.owner, e.page.ID, pages.LinkUpdate{Password: "mật khẩu mới"}); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.post(e.publicTok(gen), e.answers("K7", "Kỹ thuật"), "192.0.2.2"); code != http.StatusForbidden {
		t.Errorf("token from before the password change accepted: %d", code)
	}
	newGen, err := e.a.pages.PublicLinkGen(ctx, e.page.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.a.pages.DisablePublicLink(ctx, e.owner, e.page.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := e.post(e.publicTok(newGen), e.answers("K8", "Kỹ thuật"), "192.0.2.3"); code != http.StatusForbidden {
		t.Errorf("revoked link accepted: %d", code)
	}
}

func TestFormClosesItselfAtTheCap(t *testing.T) {
	e := newFormEnv(t)
	if _, err := e.a.liveSrv.EditAsSystem(context.Background(), e.page.ID, form.Kind.Name, 5, func(_ int64, recs []live.Record) ([]live.Op, error) {
		s := form.Load(recs).Sys
		s.Count = form.MaxResponses - 1
		data, _ := json.Marshal(s)
		return []live.Op{{Op: "set", Coll: "sys", ID: "form", Data: data}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, out := e.post(e.liveTok(e.viewer.ID), e.answers("Cuối", "Kỹ thuật"), ""); code != http.StatusCreated {
		t.Fatalf("last submit = %d %v", code, out)
	}
	if f := e.form(); f.Settings.Closed != 1 || f.Sys.Count != form.MaxResponses {
		t.Fatalf("after the cap: closed %d, count %d", f.Settings.Closed, f.Sys.Count)
	}
	e.settings(`{"closed":null}`)
	if code, _ := e.post(e.liveTok(e.viewer.ID), e.answers("Thừa", "Kỹ thuật"), ""); code != http.StatusForbidden {
		t.Errorf("submit past the cap = %d", code)
	}
}

func TestFormPublicAnswersAtTheCapStopPublicOnly(t *testing.T) {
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
	if _, err := e.a.liveSrv.EditAsSystem(ctx, e.page.ID, form.Kind.Name, 5, func(_ int64, recs []live.Record) ([]live.Op, error) {
		s := form.Load(recs).Sys
		s.Count = form.MaxResponses - 1
		data, _ := json.Marshal(s)
		return []live.Op{{Op: "set", Coll: "sys", ID: "form", Data: data}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, out := e.post(e.publicTok(gen), e.answers("Khách cuối", "Kỹ thuật"), "192.0.2.7"); code != http.StatusCreated {
		t.Fatalf("last public submit = %d %v", code, out)
	}
	if f := e.form(); f.Settings.Closed == 1 || f.Settings.Public == 1 {
		t.Fatalf("public answers at the cap: closed %d public %d; want open with public answers off", f.Settings.Closed, f.Settings.Public)
	}
}

func TestFormHeaderFollowsFieldEdits(t *testing.T) {
	e := newFormEnv(t)
	name := e.field("Họ và tên")
	fields := e.form().Fields
	at, err := sheet.KeyBetween(fields[len(fields)-1].At, "")
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.a.liveSrv.Update(context.Background(), e.owner.ID, e.page.ID, form.Kind.Name, 5, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{
			{Op: "patch", Coll: "fields", ID: name, Fields: map[string]json.RawMessage{"label": json.RawMessage(`"Tên"`)}},
			{Op: "set", Coll: "fields", ID: "zz", Data: json.RawMessage(`{"at":"` + at + `","type":"text","label":"Câu mới"}`)},
		}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var got string
	for i := 0; i < 300; i++ {
		if got = e.rows(); strings.HasPrefix(got, "Người gửi|Tên|") && strings.HasSuffix(got, "|Câu mới|") {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("header = %q", got)
}

func TestFormLargestResponseFitsOneSheetRow(t *testing.T) {
	e := newFormEnv(t)
	fields := e.form().Fields
	at := fields[len(fields)-1].At
	var ops []live.Op
	answers := map[string]string{e.field("Họ và tên"): "An", e.field("Bạn làm ở bộ phận nào?"): "Kỹ thuật"}
	for i := range 6 {
		next, err := sheet.KeyBetween(at, "")
		if err != nil {
			t.Fatal(err)
		}
		at = next
		id := fmt.Sprint("big", i)
		ops = append(ops, live.Op{Op: "set", Coll: "fields", ID: id, Data: json.RawMessage(`{"at":"` + at + `","type":"longtext","label":"Dài ` + id + `"}`)})
		answers[id] = strings.Repeat("<", (form.MaxTotalRunes-20)/6)
	}
	if _, err := e.a.liveSrv.Update(context.Background(), e.owner.ID, e.page.ID, form.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) { return ops, nil }); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"answers": answers})
	if code, out := e.post(e.liveTok(e.viewer.ID), string(body), ""); code != http.StatusCreated {
		t.Fatalf("largest response = %d %v", code, out)
	}
}

func TestFormOnlyOwnerOpensPublicAnswersOrCloses(t *testing.T) {
	e := newFormEnv(t)
	ctx := context.Background()
	editor := mustUser(t, e.a, "editor@example.com")
	if err := e.a.pages.SetShare(ctx, e.owner, e.page.ID, editor.Email, pages.RoleEdit); err != nil {
		t.Fatal(err)
	}
	write := func(uid int64, op live.Op) error {
		_, err := e.a.liveSrv.Update(ctx, uid, e.page.ID, form.Kind.Name, 5, func(int64, []live.Record) ([]live.Op, error) { return []live.Op{op}, nil })
		return err
	}
	patch := func(f string) live.Op {
		var m map[string]json.RawMessage
		if err := json.Unmarshal([]byte(f), &m); err != nil {
			t.Fatal(err)
		}
		return live.Op{Op: "patch", Coll: "settings", ID: "form", Fields: m}
	}
	for _, op := range []live.Op{patch(`{"public":1}`), patch(`{"closed":1}`), {Op: "delete", Coll: "settings", ID: "form"},
		{Op: "set", Coll: "settings", ID: "form", Data: json.RawMessage(`{"title":"X","public":1}`)}} {
		if err := write(editor.ID, op); err == nil {
			t.Errorf("editor applied %+v", op)
		}
	}
	if err := write(editor.ID, patch(`{"title":"Tiêu đề mới"}`)); err != nil {
		t.Errorf("editor title change refused: %v", err)
	}
	if err := write(e.owner.ID, patch(`{"public":1,"closed":1}`)); err != nil {
		t.Errorf("owner refused: %v", err)
	}
	if s := e.form().Settings; s.Public != 1 || s.Closed != 1 || s.Title != "Tiêu đề mới" {
		t.Errorf("settings = %+v", s)
	}
}
