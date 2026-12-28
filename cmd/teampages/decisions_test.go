package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func decision(id, text, fields string) live.Op {
	if fields != "" {
		fields = "," + fields
	}
	raw, _ := json.Marshal([]doc.Run{{T: text}})
	return live.Op{Op: "set", Coll: "blocks", ID: id, Data: json.RawMessage(`{"at":"a5","type":"quote","tone":"decision","runs":` + string(raw) + fields + `}`)}
}

func (e *docTaskEnv) decisions(q doc.DecisionQuery) string {
	e.Helper()
	got, more, err := e.a.decisions.List(e.ctx, q)
	e.must(err)
	var out []string
	for _, d := range got {
		s := d.Block
		if d.Lost {
			s += "?"
		}
		if d.Newer != nil {
			s += ">" + d.Newer.Block
		}
		out = append(out, s)
	}
	if more {
		out = append(out, "+")
	}
	return strings.Join(out, " ")
}

func (e *docTaskEnv) all(u auth.User) string {
	e.Helper()
	return e.decisions(doc.DecisionQuery{Viewer: u.ID})
}

func (e *docTaskEnv) want(what, got, want string) {
	e.Helper()
	if got != want {
		e.Errorf("%s = %q, want %q", what, got, want)
	}
}

func TestDecisionIndexFollowsEveryChange(t *testing.T) {
	e := newDocTaskEnv(t)
	an := fmt.Sprintf(`"who":%d`, e.an.ID)
	e.must(e.write(e.owner, e.page, decision("d1", "Dùng SQLite", an+`,"due":"2026-12-20"`), decision("d2", "Bỏ bản in", `"due":"2026-12-28","status":"proposed"`), decision("d3", "Không ngày", ""), decision("d4", " ", ""),
		live.Op{Op: "set", Coll: "blocks", ID: "n1", Data: json.RawMessage(`{"at":"a1","type":"quote","tone":"note","runs":[{"t":"Ghi chú"}]}`)}))
	e.want("newest day first", e.all(e.binh), "d2 d1 d3")
	for name, c := range map[string]struct {
		q    doc.DecisionQuery
		want string
	}{
		"no accents":       {doc.DecisionQuery{Words: "bo BAN"}, "d2"},
		"accents typed":    {doc.DecisionQuery{Words: "Bỏ"}, "d2"},
		"words apart":      {doc.DecisionQuery{Words: "sqlite dung"}, "d1"},
		"no wildcard":      {doc.DecisionQuery{Words: "%"}, ""},
		"status proposed":  {doc.DecisionQuery{Status: "proposed"}, "d2"},
		"status decided":   {doc.DecisionQuery{Status: "decided"}, "d1 d3"},
		"person":           {doc.DecisionQuery{Who: e.an.ID}, "d1"},
		"another person":   {doc.DecisionQuery{Who: e.binh.ID}, ""},
		"page":             {doc.DecisionQuery{Page: e.page}, "d2 d1 d3"},
		"block":            {doc.DecisionQuery{Page: e.page, Links: []string{e.page + "#d1"}}, "d1"},
		"stopped at limit": {doc.DecisionQuery{Limit: 2}, "d2 d1 +"},
	} {
		c.q.Viewer = e.binh.ID
		e.want(name, e.decisions(c.q), c.want)
	}
	step := func(name, want string, ops ...live.Op) {
		t.Helper()
		e.must(e.write(e.owner, e.page, ops...))
		e.want(name, e.all(e.binh), want)
	}
	step("moved", "d2 d1 d3", patch("d1", `{"at":"a9"}`))
	step("made a note by an old tab", "d2 d3", patch("d1", `{"tone":"note"}`))
	step("and back", "d2 d1 d3", patch("d1", `{"tone":"decision"}`))
	step("made a line by an old tab", "d2 d3", patch("d1", `{"type":"paragraph","tone":null}`))
	step("undone", "d2 d1 d3", patch("d1", `{"type":"quote","tone":"decision"}`))
	step("deleted", "d1 d3", remove("d2"))
	step("only a suggestion left", "d3", patch("d1", fmt.Sprintf(`{"runs":[{"t":"Mới","s":"s1","k":"+","u":%d,"n":"owner","w":1}]}`, e.owner.ID)))
	step("a note turned into a decision", "d3 n1", patch("n1", `{"tone":"decision"}`), patch("d3", `{"due":"2026-12-01"}`))
	if notes := e.notes(e.an); notes != "" {
		t.Errorf("a decision notified: %q", notes)
	}
}

func TestDecisionsShowOnlyWhatTheReaderCanOpenNow(t *testing.T) {
	e := newDocTaskEnv(t)
	secret := e.newPage("Lương thưởng")
	for _, u := range []auth.User{e.an, e.binh} {
		e.must(e.a.pages.RemoveShare(e.ctx, e.owner, secret, u.Email))
	}
	e.must(e.write(e.owner, secret, decision("s1", "Tăng lương", fmt.Sprintf(`"who":%d,"due":"2026-12-28"`, e.owner.ID)), decision("s2", "Quay lại", `"status":"replaced","newer":"`+e.page+`#d1"`)))
	e.must(e.write(e.owner, e.page,
		decision("d1", "Dùng SQLite", fmt.Sprintf(`"who":%d,"due":"2026-12-20","status":"replaced","newer":"%s#s1"`, e.an.ID, secret)),
		decision("d2", "Cũ", `"due":"2026-12-19","status":"replaced","newer":"#d1"`),
		decision("d3", "Chính nó", `"due":"2026-12-18","status":"replaced","newer":"#d3"`),
		decision("d4", "Vòng", `"due":"2026-12-17","status":"replaced","newer":"#d5"`),
		decision("d5", "Vòng lại", `"due":"2026-12-16","status":"replaced","newer":"#d4"`),
		decision("d6", "Không còn", `"due":"2026-12-15","status":"replaced","newer":"#gone"`),
		decision("d7", "Vẫn dùng", `"due":"2026-12-14","status":"decided","newer":"#d1"`)))
	e.want("the owner", e.all(e.owner), "s1 d1>s1 d2>d1 d3 d4>d5 d5>d4 d6 d7 s2>d1")
	e.want("a reader of one page", e.all(e.binh), "d1 d2>d1 d3 d4>d5 d5>d4 d6 d7")
	e.want("someone else", e.all(e.x), "")
	e.want("the limit counts only their own", e.decisions(doc.DecisionQuery{Viewer: e.binh.ID, Limit: 7}), "d1 d2>d1 d3 d4>d5 d5>d4 d6 d7")
	e.want("asking for the hidden page", e.decisions(doc.DecisionQuery{Viewer: e.binh.ID, Page: secret}), "")
	e.want("asking for the hidden person", e.decisions(doc.DecisionQuery{Viewer: e.binh.ID, Who: e.owner.ID}), "")
	choices := func(u auth.User) string {
		t.Helper()
		ps, who, _, err := e.a.decisions.Choices(e.ctx, u.ID)
		e.must(err)
		var out []string
		for _, p := range ps {
			out = append(out, p.Title)
		}
		for _, p := range who {
			out = append(out, p.Name)
		}
		return strings.Join(out, ",")
	}
	e.want("choices of a reader", choices(e.binh), "Kế hoạch,an")
	e.want("choices of a stranger", choices(e.x), "")

	e.must(e.a.pages.RemoveShare(e.ctx, e.owner, e.page, e.an.Email))
	e.want("the person lost the page", e.decisions(doc.DecisionQuery{Viewer: e.binh.ID, Links: []string{e.page + "#d1"}}), "d1?")
	e.want("and is no choice", choices(e.binh)+"|"+e.decisions(doc.DecisionQuery{Viewer: e.binh.ID, Who: e.an.ID}), "Kế hoạch|")
	e.want("the person themselves", e.all(e.an), "")

	e.exec(`DELETE FROM doc_decision_pages WHERE page_id = ?`, secret)
	building, err := e.a.decisions.CatchUp(e.ctx, e.binh.ID)
	if n := e.count(`SELECT count(*) FROM doc_decision_pages WHERE page_id = ?`, secret); err != nil || building || n != 0 {
		t.Errorf("a reader's list touched a page of others: %v %v %d", building, err, n)
	}
	e.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 21)
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) SELECT printf('0000-%05d', i), ?, 'x', 1, 1, 1, 'doc' FROM n`, e.owner.ID)
	e.exec(`INSERT INTO live_stores(page_id, seq, bytes, records, kind) SELECT id, 1, 1, 1, 'doc' FROM pages WHERE id LIKE '0000-%'`)
	for _, want := range []bool{true, false} {
		if out, err := e.a.decisions.Listed(e.ctx, doc.DecisionQuery{Viewer: e.owner.ID}, ""); err != nil || out.Building != want {
			t.Errorf("building = %v, want %v; %v", out.Building, want, err)
		}
	}
	e.exec(`DELETE FROM pages WHERE id LIKE '0000-%'`)

	e.exec(`UPDATE pages SET live_kind = '' WHERE id = ?`, e.page)
	e.want("no longer a document", e.all(e.binh), "")
	e.exec(`UPDATE pages SET live_kind = 'doc' WHERE id = ?`, e.page)
	e.must(e.a.pages.Delete(e.ctx, e.owner, e.page))
	e.want("in the trash", e.all(e.binh)+choices(e.binh), "")
	e.want("a link into the trash", e.all(e.owner), "s1 s2")
	e.exec(`DELETE FROM pages WHERE id IN (?, ?)`, e.page, secret)
	if n := e.count(`SELECT (SELECT count(*) FROM doc_decisions) + (SELECT count(*) FROM doc_decision_pages)`); n != 0 {
		t.Errorf("%d rows outlive the pages", n)
	}
}

func TestDecisionIndexIsRebuiltWhenMissing(t *testing.T) {
	e := newDocTaskEnv(t)
	forget := func() { e.exec(`DELETE FROM doc_decisions`); e.exec(`DELETE FROM doc_decision_pages`) }
	e.must(e.write(e.owner, e.page, decision("d1", "Một", ""), decision("d2", "Hai", ""), task("t1", "Việc", 0, "")))
	e.exec(`UPDATE live_records SET data = '{' WHERE id = 't1'`)
	forget()
	if next, n, err := e.a.decisions.Fill(e.ctx, ""); err != nil || n != 1 || next != "" {
		t.Fatalf("filled %d, next %q, %v", n, next, err)
	}
	if got := e.count(`SELECT count(*) FROM doc_decisions`); got != 2 {
		t.Errorf("%d decisions after filling", got)
	}
	if _, n, err := e.a.decisions.Fill(e.ctx, ""); err != nil || n != 0 {
		t.Errorf("filled again: %d %v", n, err)
	}
	forget()
	e.must(e.write(e.owner, e.page, patch("d1", `{"runs":[{"t":"Một nữa"}]}`)))
	if got := e.count(`SELECT count(*) FROM doc_decisions`); got != 2 {
		t.Errorf("%d decisions after an edit before the filling", got)
	}

	forget()
	e.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind) SELECT printf('0000-%05d', i), ?, 'x', 1, 1, 1, 'doc' FROM n`, doc.FillAtOnce, e.owner.ID)
	e.exec(`INSERT INTO live_stores(page_id, seq, bytes, records, kind) SELECT id, 1, 1, 1, 'doc' FROM pages WHERE id LIKE '0000-%'`)
	next, n, err := e.a.decisions.Fill(e.ctx, "")
	if err != nil || n != doc.FillAtOnce || next == "" {
		t.Fatalf("the first run filled %d, next %q, %v", n, next, err)
	}
	if next, n, err = e.a.decisions.Fill(e.ctx, next); err != nil || n != 1 || next != "" {
		t.Errorf("the second run filled %d, next %q, %v", n, next, err)
	}
	e.want("in the end", e.all(e.owner), "d1 d2")
}

func TestDecisionInADraftOrASuggestionIsNotListed(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, decision("d1", "Cũ", `"status":"proposed"`)))
	_, err := e.a.liveSrv.DraftStart(e.ctx, e.owner.ID, e.page)
	e.must(err)
	_, err = e.a.liveSrv.DraftWrite(e.ctx, e.owner.ID, e.page, []live.Op{decision("d1", "Mới", fmt.Sprintf(`"status":"decided","who":%d,"due":"2026-12-28"`, e.an.ID)), decision("d2", "Riêng", "")})
	e.must(err)
	e.want("the draft", e.all(e.owner)+"|"+e.decisions(doc.DecisionQuery{Viewer: e.owner.ID, Words: "moi"}), "d1|")
	_, _, err = e.a.liveSrv.DraftPublish(e.ctx, e.owner.ID, e.page, nil)
	e.must(err)
	e.want("published", e.decisions(doc.DecisionQuery{Viewer: e.owner.ID, Who: e.an.ID, Status: "decided", Words: "moi"}), "d1")

	e.must(e.a.pages.SetShare(e.ctx, e.owner, e.page, e.binh.Email, pages.RoleView))
	pending := live.Op{Op: "set", Coll: "blocks", ID: "s1", Data: json.RawMessage(fmt.Sprintf(`{"at":"a7","type":"paragraph","runs":[{"t":"Đề xuất","s":"x1","k":"+","u":%d,"n":"binh","w":1}]}`, e.binh.ID))}
	_ = e.write(e.binh, e.page, pending)
	e.must(e.write(e.owner, e.page, live.Op{Op: "set", Coll: "blocks", ID: "s2", Data: json.RawMessage(fmt.Sprintf(`{"at":"a8","type":"quote","tone":"decision","runs":[{"t":"Chờ","s":"x2","k":"+","u":%d,"n":"owner","w":1}]}`, e.owner.ID))}))
	if got := e.all(e.owner); strings.Contains(got, "s1") || strings.Contains(got, "s2") {
		t.Errorf("a suggestion is listed: %q", got)
	}
}

func TestDecisionKeepsAPersonWhoLostThePage(t *testing.T) {
	e := newDocTaskEnv(t)
	an := fmt.Sprintf(`"who":%d,"due":"2026-12-20"`, e.an.ID)
	if err := e.write(e.owner, e.page, decision("d0", "Ai đó", fmt.Sprintf(`"who":%d`, e.x.ID))); err == nil {
		t.Error("a person who cannot open the page was named")
	}
	e.must(e.write(e.owner, e.page, decision("d1", "Dùng SQLite", an)))
	e.must(e.a.pages.RemoveShare(e.ctx, e.owner, e.page, e.an.Email))
	e.must(e.write(e.owner, e.page, patch("d1", `{"runs":[{"t":"Dùng SQLite nhé"}]}`)))
	e.must(e.write(e.owner, e.page, remove("d1")))
	e.must(e.write(e.owner, e.page, decision("d1", "Dùng SQLite nhé", an)))
	e.must(e.write(e.owner, e.page, remove("d1"), decision("m1", "Dùng SQLite nhé", an)))
	if err := e.write(e.owner, e.page, decision("d2", "Việc khác", an)); err == nil {
		t.Error("a new decision took a person who lost the page")
	}
	e.want("after all", e.all(e.owner), "m1?")

	maintain(e.ctx, e.a, time.Now(), time.Hour)
	if n := e.count(`SELECT count(*) FROM doc_decisions WHERE gone_at <> 0`); n == 0 {
		t.Error("a decision deleted today was forgotten")
	}
	e.exec(`UPDATE doc_decisions SET gone_at = 1 WHERE gone_at <> 0`)
	maintain(e.ctx, e.a, time.Now(), time.Hour)
	if n := e.count(`SELECT count(*) FROM doc_decisions WHERE gone_at <> 0`); n != 0 {
		t.Errorf("%d old rows kept", n)
	}
}

func TestDeciderIsAssignedOnlyByNamingThem(t *testing.T) {
	e := newDocTaskEnv(t)
	an := fmt.Sprintf(`"who":%d`, e.an.ID)
	e.must(e.write(e.owner, e.page, decision("d1", "Gọi", an), decision("d2", "Viết", an)))
	e.must(e.write(e.owner, e.page, patch("d1", `{"type":"check","tone":null}`)))
	time.Sleep(100 * time.Millisecond)
	e.wantNotes(e.an, "")
	if n := e.count(`SELECT count(*) FROM doc_tasks WHERE page_id = ? AND who <> 0 AND gone_at = 0`, e.page); n != 0 {
		t.Errorf("%d tasks were given to a decider", n)
	}
	e.must(e.write(e.owner, e.page, task("d2", "Viết", e.an.ID, "2026-12-31")))
	e.wantNotes(e.an, "assign:bd2")
}

func TestDecisionThroughHistoryCopyAndTemplate(t *testing.T) {
	e := newDocTaskEnv(t)
	other := e.newPage("Trang khác")
	e.must(e.write(e.owner, other, decision("o1", "Ở nơi khác", "")))
	full := fmt.Sprintf(`"who":%d,"due":"2026-12-20","status":"replaced"`, e.an.ID)
	e.must(e.write(e.owner, e.page, decision("d1", "Một", full+`,"newer":"#d2"`), decision("d2", "Hai", full+`,"newer":"`+other+`#o1"`)))
	_, err := e.a.liveSrv.DraftStart(e.ctx, e.owner.ID, e.page)
	e.must(err)
	_, err = e.a.liveSrv.DraftWrite(e.ctx, e.owner.ID, e.page, []live.Op{task("t1", "Khác", 0, "")})
	e.must(err)
	_, _, err = e.a.liveSrv.DraftPublish(e.ctx, e.owner.ID, e.page, nil)
	e.must(err)
	e.must(e.write(e.owner, e.page, remove("d1"), remove("d2")))
	history, err := e.a.liveSrv.History(e.ctx, e.owner.ID, e.page)
	e.must(err)
	i := slices.IndexFunc(history, func(s live.Snapshot) bool { return s.Reason == "draft" })
	_, err = e.a.liveSrv.Restore(e.ctx, e.owner.ID, e.page, history[i].ID)
	e.must(err)
	e.want("restored", e.decisions(doc.DecisionQuery{Viewer: e.owner.ID, Page: e.page, Who: e.an.ID}), "d1>d2 d2>o1")

	_, recs, err := e.a.liveSrv.TemplateRecords(e.ctx, e.owner.ID, e.page)
	e.must(err)
	raw, _ := json.Marshal(recs)
	for _, bad := range []string{`"who"`, other} {
		if strings.Contains(string(raw), bad) {
			t.Errorf("a template carries %s: %s", bad, raw)
		}
	}
	if !strings.Contains(string(raw), `"newer":"#d2"`) || !strings.Contains(string(raw), `"status":"replaced"`) {
		t.Errorf("a template lost the fields: %s", raw)
	}

	copied, err := e.a.pages.Copy(e.ctx, e.owner, e.page, pages.CopyInput{Title: "Bản sao"})
	e.must(err)
	e.want("copied", e.decisions(doc.DecisionQuery{Viewer: e.owner.ID, Page: copied.ID}), "d1>d2 d2>o1")
	if n := e.count(`SELECT count(*) FROM doc_decisions WHERE page_id = ? AND newer_page = ?`, copied.ID, copied.ID); n != 1 {
		t.Errorf("the link inside the copy points elsewhere (%d)", n)
	}
	if n := e.count(`SELECT count(*) FROM doc_decisions WHERE page_id = ? AND who <> 0`, copied.ID); n != 0 {
		t.Error("the copy names a person")
	}
}

func TestDecisionPublicStreamHidesThePerson(t *testing.T) {
	e := newDocTaskEnv(t)
	other := e.newPage("Trang khác")
	e.must(e.write(e.owner, e.page, decision("d1", "Dùng SQLite", fmt.Sprintf(`"who":%d,"due":"2026-12-20","status":"replaced","newer":"%s#x"`, e.an.ID, other))))
	_, recs, err := e.a.live.Snapshot(e.ctx, e.page)
	e.must(err)
	for _, r := range recs {
		if raw := string(doc.Kind.PublicRecord(r).Data); r.ID == "d1" && (strings.Contains(raw, "who") || strings.Contains(raw, other) || !strings.Contains(raw, "2026-12-20")) {
			t.Errorf("a visitor reads %s", raw)
		}
	}
}

func TestDecisionDoesNotNameSomeoneWhoMayNoLongerSignIn(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.a.pages.InviteGuest(e.ctx, e.owner, e.page, "guest@out.test", "view", time.Now().Add(time.Hour)))
	guest, err := e.a.store.UpsertUser(e.ctx, "guest@out.test", "Khách", "")
	e.must(err)
	e.must(e.write(e.owner, e.page, decision("d1", "Một", fmt.Sprintf(`"who":%d`, e.an.ID)), decision("d2", "Hai", fmt.Sprintf(`"who":%d`, guest.ID))))
	e.want("before", e.all(e.owner), "d1 d2")
	e.must(e.a.store.RemoveAllowed(e.ctx, e.an.Email))
	e.want("after", e.all(e.owner), "d1? d2")
	e.want("by that person", e.decisions(doc.DecisionQuery{Viewer: e.owner.ID, Who: e.an.ID}), "")
	_, people, _, err := e.a.decisions.Choices(e.ctx, e.owner.ID)
	e.must(err)
	if len(people) != 1 || people[0].ID != guest.ID {
		t.Errorf("choices = %+v", people)
	}
}

func TestDecisionsOfANeverOpenedDocumentAreListed(t *testing.T) {
	e := newDocTaskEnv(t)
	seed := func(md string) []pages.File {
		raw, _ := json.Marshal(map[string]string{"markdown": md})
		files := templates.Shell(doc.Kind.Name, "Biên bản", nil)
		return append(slices.DeleteFunc(files, func(f pages.File) bool { return f.Path == doc.Kind.SeedFile }), pages.File{Path: doc.Kind.SeedFile, Data: raw})
	}
	listed := func(u auth.User) string {
		t.Helper()
		out, err := e.a.decisions.Listed(e.ctx, doc.DecisionQuery{Viewer: u.ID}, "")
		e.must(err)
		var ids []string
		for _, d := range out.Items {
			ids = append(ids, d.Text)
		}
		return strings.Join(ids, " ")
	}
	p, err := e.a.pages.Create(e.ctx, e.owner, "Biên bản", seed("> [!DECISION]\n> (proposed)\n> Một\n\n> [!DECISION]\n> Hai"))
	e.must(err)
	e.want("published", listed(e.owner), "Một Hai")
	e.want("to someone else", listed(e.an), "")
	e.want("to link to, while its block ids can still change", e.decisions(doc.DecisionQuery{Viewer: e.owner.ID, Except: e.page}), "")
	if n := e.count(`SELECT count(*) FROM live_stores WHERE page_id = ? AND seq > 0`, p.ID); n != 0 {
		t.Error("listing opened the document")
	}
	_, err = e.a.pages.NewVersion(e.ctx, e.owner, p.ID, p.CurrentVersion, seed("> [!DECISION]\n> Ba"), nil)
	e.must(err)
	e.want("a new version", listed(e.owner), "Ba")
	_, err = e.a.liveSrv.View(e.ctx, e.owner.ID, p.ID, doc.Kind.Name)
	e.must(err)
	e.must(e.write(e.owner, p.ID, patch("b1", `{"runs":[{"t":"Bốn"}]}`)))
	e.want("opened and edited", listed(e.owner), "Bốn")
}

func TestDecisionIndexForgetsWhatWasDeletedWhileItWasBroken(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, decision("d1", "Một", ""), decision("d2", "Hai", "")))
	e.exec(`DELETE FROM doc_decision_pages`)
	e.exec(`UPDATE live_records SET deleted = 1, data = NULL WHERE id = 'd1'`)
	_, _, err := e.a.decisions.Fill(e.ctx, "")
	e.must(err)
	e.want("rebuilt", e.all(e.owner), "d2")
}

func TestACopyOfAPageDoesNotLinkBackToIt(t *testing.T) {
	e := newDocTaskEnv(t)
	e.must(e.write(e.owner, e.page, decision("d1", "Một", `"status":"replaced","newer":"`+e.page+`#d2"`), decision("d2", "Hai", "")))
	copied, err := e.a.pages.Copy(e.ctx, e.owner, e.page, pages.CopyInput{Title: "Bản sao"})
	e.must(err)
	if n := e.count(`SELECT count(*) FROM doc_decisions WHERE page_id = ? AND newer_page = ?`, copied.ID, copied.ID); n != 1 {
		t.Errorf("%d links stay inside the copy", n)
	}
}
