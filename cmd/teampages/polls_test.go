package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type pollEnv struct {
	sharedEnv
	db *sql.DB
}

func newPollEnv(t *testing.T) pollEnv {
	t.Helper()
	e := pollEnv{sharedEnv: newSharedEnv(t)}
	d, err := db.Open(filepath.Join(e.cfg.DataDir, "app.db"))
	e.must(t, err)
	t.Cleanup(func() { d.Close() })
	e.db = d
	if _, err := d.Exec(`UPDATE users SET name = CASE id WHEN ?1 THEN 'Chi Reader' ELSE 'Anh Owner' END`, e.reader.ID); err != nil {
		t.Fatal(err)
	}
	return e
}

func newPoll(settings string) string {
	return `{"q":"Ăn gì?","choices":[{"id":"pho","t":"Phở"},{"id":"bun","t":"Bún"},{"id":"com","t":"Cơm"}]` + settings + `}`
}

func pollOp(id, settings string) live.Op {
	return live.Op{Op: "set", Coll: "blocks", ID: id, Data: json.RawMessage(`{"at":"a7","type":"quote","poll":` + newPoll(settings) + `}`)}
}

func (e pollEnv) put(t *testing.T, id, settings string) {
	t.Helper()
	e.must(t, e.write(t, e.owner, e.src.ID, pollOp(id, settings)))
}

func (e pollEnv) act(t *testing.T, sess, page, body string) (int, string) {
	t.Helper()
	return e.call(t, contentHost, "POST", "/t/"+e.frameToken(t, sess, page)+"/_live/polls", "", body)
}

func (e pollEnv) shown(t *testing.T, block string) string {
	t.Helper()
	v, err := e.a.liveSrv.View(e.ctx, e.owner.ID, e.src.ID, doc.Kind.Name)
	e.must(t, err)
	for _, b := range doc.Load(v.Records).Blocks() {
		if b.ID == block {
			data, _ := doc.Marshal(b.Poll)
			return string(data)
		}
	}
	return "null"
}

func (e pollEnv) voteSeeing(t *testing.T, sess, block, poll string, choices ...string) (int, string) {
	t.Helper()
	list, _ := json.Marshal(append([]string{}, choices...))
	return e.act(t, sess, e.src.ID, fmt.Sprintf(`{"act":"vote","block":%q,"poll":%s,"choices":%s}`, block, poll, list))
}

func (e pollEnv) vote(t *testing.T, sess, block string, choices ...string) (int, string) {
	t.Helper()
	return e.voteSeeing(t, sess, block, e.shown(t, block), choices...)
}

func (e pollEnv) ok(t *testing.T, sess, block string, choices ...string) string {
	t.Helper()
	status, body := e.vote(t, sess, block, choices...)
	if status != http.StatusOK {
		t.Fatalf("vote = %d %s", status, body)
	}
	return body
}

func (e pollEnv) read(t *testing.T, tok, query string) (int, string, doc.PollsOut) {
	t.Helper()
	status, body := e.call(t, contentHost, "GET", "/t/"+tok+"/_live/polls"+query, "", "")
	var out doc.PollsOut
	_ = json.Unmarshal([]byte(body), &out)
	return status, body, out
}

func (e pollEnv) see(t *testing.T, sess, block string) doc.PollResult {
	t.Helper()
	status, body, out := e.read(t, e.frameToken(t, sess, e.src.ID), "")
	if status != http.StatusOK {
		t.Fatalf("polls = %d %s", status, body)
	}
	return out.Polls[block]
}

func (e pollEnv) stored(t *testing.T) string {
	t.Helper()
	rows, err := e.db.Query(`SELECT block_id || ':' || user_id || ':' || choice_id || ':' || anon FROM poll_votes ORDER BY 1`)
	e.must(t, err)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		e.must(t, rows.Scan(&s))
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func (e pollEnv) publicToken(t *testing.T, page string) string {
	t.Helper()
	if _, err := e.a.pages.EnablePublicLink(e.ctx, e.owner, page); err != nil {
		t.Fatal(err)
	}
	o, err := e.a.pages.PublicLinkOptions(e.ctx, e.owner, page)
	e.must(t, err)
	_, body := e.call(t, appHost, "GET", "/p/"+o.Token+"/frame-url?own=1", "", "")
	var out struct{ URL string }
	e.must(t, json.Unmarshal([]byte(body), &out))
	return tokenIn(t, out.URL)
}

func TestAViewerVotesChangesAndWithdraws(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", "")
	if r := e.see(t, e.readerSess, "p1"); !r.Can || !r.Open || r.Result != nil || len(r.Mine) != 0 {
		t.Fatalf("before voting = %+v", r)
	}
	e.ok(t, e.readerSess, "p1", "pho")
	if r := e.see(t, e.readerSess, "p1"); r.Result == nil || r.Result.Voters != 1 || r.Result.Counts["pho"] != 1 || r.Result.Names["pho"][0] != "Chi Reader" {
		t.Errorf("after voting = %+v %+v", r, r.Result)
	}
	if r := e.see(t, e.ownerSess, "p1"); r.Result != nil {
		t.Errorf("the author sees results without voting: %+v", r.Result)
	}
	e.ok(t, e.readerSess, "p1", "bun")
	if got, want := e.stored(t), fmt.Sprintf("p1:%d:bun:0", e.reader.ID); got != want {
		t.Errorf("changed vote = %q, want %q", got, want)
	}
	for name, body := range map[string]string{
		"two answers":     `{"act":"vote","block":"p1","poll":` + newPoll("") + `,"choices":["pho","bun"]}`,
		"unknown choice":  `{"act":"vote","block":"p1","poll":` + newPoll("") + `,"choices":["xoi"]}`,
		"no such poll":    `{"act":"vote","block":"b1","choices":["pho"]}`,
		"unknown act":     `{"act":"peek","block":"p1"}`,
		"a viewer clears": `{"act":"clear","block":"p1"}`,
		"a viewer asks":   `{"act":"held","block":"p1"}`,
	} {
		time.Sleep(300 * time.Millisecond)
		if status, out := e.act(t, e.readerSess, e.src.ID, body); status != http.StatusConflict && status != http.StatusForbidden || strings.Contains(out, "bun") {
			t.Errorf("%s = %d %s", name, status, out)
		}
	}
	if body := e.ok(t, e.readerSess, "p1"); strings.Contains(body, "result") || e.stored(t) != "" {
		t.Errorf("withdrawn = %s, stored %q", body, e.stored(t))
	}
	if status, _ := e.act(t, e.outsideSess, e.host.ID, `{"act":"vote","block":"p1","source":"`+e.src.ID+`","poll":`+newPoll("")+`,"choices":["pho"]}`); status != http.StatusForbidden {
		t.Errorf("someone without access voted: %d", status)
	}
}

func TestAPollOnALockedPageStillTakesVotes(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", "")
	_, before, err := e.a.liveSrv.Visible(e.ctx, e.owner.ID, e.src.ID, doc.Kind.Name)
	e.must(t, err)
	e.must(t, e.a.pages.Lock(e.ctx, e.owner, e.src.ID))
	e.ok(t, e.readerSess, "p1", "pho")
	if status, _ := e.act(t, e.ownerSess, e.src.ID, `{"act":"clear","block":"p1"}`); status != http.StatusConflict {
		t.Errorf("votes of a locked page were cleared: %d", status)
	}
	if _, after, _ := e.a.liveSrv.Visible(e.ctx, e.owner.ID, e.src.ID, doc.Kind.Name); after != before {
		t.Errorf("a vote changed the page: seq %d, was %d", after, before)
	}
}

func TestOneVoteAPersonWhenRequestsMeet(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", "")
	polls := doc.NewPolls(e.db, "", "", time.Now, e.a.hub, func(string) []string { return nil }, nil)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := []string{"pho", "bun", "com"}[i%3]
			_, _ = polls.Act(e.ctx, live.PollAsk{Page: e.src.ID, UID: e.reader.ID}, live.PollAct{Act: "vote", Block: "p1", Choices: []string{c, c}, Poll: json.RawMessage(newPoll(""))})
		}()
	}
	wg.Wait()
	if got := e.stored(t); strings.Count(got, "p1:") != 1 {
		t.Errorf("votes = %q", got)
	}
}

func TestNoVoteFromTheClosingSecond(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"close":2000000000,"show":"closed"`)
	at := time.Unix(1999999999, 999e6)
	polls := doc.NewPolls(e.db, "", "", func() time.Time { return at }, e.a.hub, func(string) []string { return nil }, nil)
	ask := live.PollAsk{Page: e.src.ID, UID: e.reader.ID}
	vote := func(c string) error {
		_, err := polls.Act(e.ctx, ask, live.PollAct{Act: "vote", Block: "p1", Choices: []string{c}, Poll: json.RawMessage(newPoll(`,"close":2000000000,"show":"closed"`))})
		return err
	}
	e.must(t, vote("pho"))
	if got, err := polls.Results(e.ctx, ask); err != nil || got.Polls["p1"].Result != nil {
		t.Errorf("open poll shows %+v %v", got, err)
	}
	at = time.Unix(2000000000, 0)
	var refused *live.RefusedError
	if err := vote("bun"); !errors.As(err, &refused) {
		t.Errorf("a vote at the closing second = %v", err)
	}
	got, err := polls.Results(e.ctx, live.PollAsk{Page: e.src.ID, UID: e.owner.ID})
	if r := got.Polls["p1"]; err != nil || r.Open || r.Can || r.Result == nil || r.Result.Counts["pho"] != 1 {
		t.Errorf("closed poll = %+v %v", got, err)
	}
}

func TestWhoSeesResults(t *testing.T) {
	past := fmt.Sprintf(`,"close":%d`, time.Now().Add(-time.Hour).Unix())
	for _, c := range []struct {
		settings             string
		voter, other, public bool
	}{
		{"", true, false, false}, {`,"show":"now"`, true, true, false}, {`,"show":"closed"`, false, false, false},
		{`,"public":1`, true, false, false}, {`,"show":"now","public":1`, true, true, true}, {`,"show":"closed","public":1`, false, false, false},
		{past, true, true, false}, {past + `,"show":"closed","public":1`, true, true, true},
	} {
		e := newPollEnv(t)
		e.put(t, "p1", c.settings)
		if _, err := e.db.Exec(`INSERT INTO poll_terms(page_id, block_id, round, poll, words) VALUES (?1, 'p1', 'r', ?3, '{}');
			INSERT INTO poll_votes(page_id, block_id, user_id, choice_id) VALUES (?1, 'p1', ?2, 'pho')`, e.src.ID, e.reader.ID, newPoll(c.settings)); err != nil {
			t.Fatal(err)
		}
		if got := e.see(t, e.readerSess, "p1").Result != nil; got != c.voter {
			t.Errorf("%s: a voter sees results %v", c.settings, got)
		}
		if got := e.see(t, e.ownerSess, "p1").Result != nil; got != c.other {
			t.Errorf("%s: the author without a vote sees results %v", c.settings, got)
		}
		tok := e.publicToken(t, e.src.ID)
		_, body, out := e.read(t, tok, "")
		if got := out.Polls["p1"].Result != nil; got != c.public || strings.Contains(body, "Reader") || out.Polls["p1"].Can || len(out.Polls["p1"].Mine) != 0 {
			t.Errorf("%s: a public reader gets %s", c.settings, body)
		}
		_, render, err := signFrame(e.ctx, e.cfg, e.a.pages, e.src.ID, e.reader.ID)
		e.must(t, err)
		if _, body, out := e.read(t, tokenIn(t, render), ""); out.Polls["p1"].Result != nil != c.public || strings.Contains(body, `"pho"]`) || strings.Contains(body, "Reader") {
			t.Errorf("%s: a thumbnail or export gets %s", c.settings, body)
		}
		if status, _ := e.call(t, contentHost, "POST", "/t/"+tok+"/_live/polls", "", `{"act":"vote","block":"p1","choices":["pho"]}`); status != http.StatusForbidden {
			t.Errorf("a public reader voted: %d", status)
		}
	}
}

func TestAnAnonymousPollStaysAnonymous(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"anon":1,"show":"now"`)
	e.ok(t, e.readerSess, "p1", "pho")
	for name, op := range map[string]live.Op{
		"patch":        patch("p1", `{"poll":`+newPoll("")+`}`),
		"set":          pollOp("p1", ""),
		"no poll":      patch("p1", `{"poll":null}`),
		"fewer":        patch("p1", `{"poll":{"q":"Ăn gì?","anon":1,"choices":[{"id":"pho","t":"Phở"},{"id":"bun","t":"Bún"}]}}`),
		"other choice": patch("p1", `{"poll":`+strings.Replace(newPoll(`,"anon":1`), `"com"`, `"xoi"`, 1)+`}`),
	} {
		var refused *live.RefusedError
		if err := e.write(t, e.owner, e.src.ID, op); !errors.As(err, &refused) || len(refused.IDs) != 1 {
			t.Errorf("%s was taken: %v", name, err)
		}
	}
	e.must(t, e.write(t, e.owner, e.src.ID, patch("p1", `{"poll":`+strings.Replace(newPoll(`,"anon":1,"show":"now"`), "Phở", "Phở bò", 1)+`}`)))
	if r := e.see(t, e.ownerSess, "p1"); !r.Anon || r.Result.Counts["pho"] != 1 || r.Result.Names != nil {
		t.Errorf("reworded = %+v", r)
	}
	e.must(t, e.write(t, e.owner, e.src.ID, remove("p1")))
	if err := e.write(t, e.owner, e.src.ID, pollOp("p1", `,"show":"now"`)); !isRefused(err) {
		t.Errorf("deleted and made again without anonymity: %v", err)
	}
	e.must(t, e.write(t, e.owner, e.src.ID, pollOp("p1", `,"anon":1,"show":"now"`)))
	if r := e.see(t, e.ownerSess, "p1"); !r.Anon || r.Result.Names != nil || r.Result.Counts["pho"] != 1 {
		t.Errorf("deleted and made again = %+v %+v", r, r.Result)
	}
	e.ok(t, e.ownerSess, "p1", "bun")
	if got := e.stored(t); strings.Contains(got, ":0") {
		t.Errorf("a vote beside anonymous ones was stored as named: %s", got)
	}
}

func TestNamedVotesBecomeAnonymousAndAreNeverNamedAgain(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"now"`)
	e.ok(t, e.readerSess, "p1", "pho")
	e.must(t, e.write(t, e.owner, e.src.ID, pollOp("p1", `,"anon":1,"show":"now"`)))
	if got := e.stored(t); !strings.HasSuffix(got, ":1") {
		t.Errorf("stored = %s", got)
	}
	if status, _ := e.act(t, e.ownerSess, e.src.ID, `{"act":"clear","block":"p1","round":"`+e.held(t, e.ownerSess, "p1", "").Round+`","poll":`+e.shown(t, "p1")+`}`); status != http.StatusOK || e.stored(t) != "" {
		t.Errorf("clear = %d, left %q", status, e.stored(t))
	}
	e.must(t, e.write(t, e.owner, e.src.ID, pollOp("p1", "")))
	var details string
	e.must(t, e.db.QueryRow(`SELECT group_concat(details) FROM audit_log WHERE action LIKE 'poll%'`).Scan(&details))
	if details != `{"block":"p1"}` {
		t.Errorf("audit = %s", details)
	}
}

func TestHistoryRestoreCannotTakeAnonymityBack(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"now"`)
	e.ok(t, e.readerSess, "p1", "pho")
	if status, body := e.call(t, contentHost, "POST", "/t/"+e.tokens(t, e.ownerSess, e.src.ID)["live"]+"/_live/checkpoint", "", "{}"); status >= 300 {
		t.Fatalf("checkpoint = %d %s", status, body)
	}
	list, err := e.a.liveSrv.History(e.ctx, e.owner.ID, e.src.ID)
	if err != nil || len(list) == 0 {
		t.Fatalf("history = %+v %v", list, err)
	}
	e.must(t, e.write(t, e.owner, e.src.ID, pollOp("p1", `,"anon":1,"show":"now"`)))
	if _, err := e.a.liveSrv.Restore(e.ctx, e.owner.ID, e.src.ID, list[0].ID); err != nil {
		t.Errorf("one poll refuses the whole restore: %v", err)
	}
	if r := e.see(t, e.ownerSess, "p1"); !r.Anon || r.Result.Counts["pho"] != 1 || r.Result.Names != nil {
		t.Errorf("after the restore = %+v %+v", r, r.Result)
	}
}

func TestADraftCannotTurnAnonymityOffAndATemplateStartsWithoutVotes(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"anon":1,"show":"now"`)
	if _, err := e.a.liveSrv.DraftStart(e.ctx, e.owner.ID, e.src.ID); err != nil {
		t.Fatal(err)
	}
	patch := live.Op{Op: "patch", Coll: "blocks", ID: "p1", Fields: map[string]json.RawMessage{"poll": json.RawMessage(newPoll(`,"show":"now"`))}}
	if _, err := e.a.liveSrv.DraftWrite(e.ctx, e.owner.ID, e.src.ID, []live.Op{patch}); err != nil {
		t.Fatal(err)
	}
	e.ok(t, e.readerSess, "p1", "pho")
	if _, _, err := e.a.liveSrv.DraftPublish(e.ctx, e.owner.ID, e.src.ID, nil); err == nil {
		t.Error("a draft turned anonymity off under a vote")
	}
	if r := e.see(t, e.ownerSess, "p1"); !r.Anon || r.Result.Counts["pho"] != 1 || r.Result.Names != nil {
		t.Errorf("after the refused draft = %+v %+v", r, r.Result)
	}

	_, recs, err := e.a.liveSrv.TemplateRecords(e.ctx, e.owner.ID, e.src.ID)
	e.must(t, err)
	copied, err := e.a.pages.Create(e.ctx, e.owner, "Bản sao", templates.Shell(doc.Kind.Name, "Bản sao", nil))
	e.must(t, err)
	if _, err := e.a.liveSrv.Fill(e.ctx, e.owner.ID, copied.ID, recs); err != nil {
		t.Fatal(err)
	}
	status, body, out := e.read(t, e.frameToken(t, e.ownerSess, copied.ID), "")
	if status != http.StatusOK || len(out.Polls) != 1 {
		t.Fatalf("polls of the copy = %d %s", status, body)
	}
	for _, r := range out.Polls {
		if r.Result == nil || r.Result.Voters != 0 {
			t.Errorf("a copy starts with votes: %+v", r.Result)
		}
	}
}

func TestRemovedPeopleLoseNamedVotesOnly(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"now"`)
	e.put(t, "p2", `,"show":"now","anon":1`)
	guest, err := e.a.store.UpsertUser(e.ctx, "guest@example.net", "Khách", "")
	e.must(t, err)
	e.must(t, e.a.pages.InviteGuest(e.ctx, e.owner, e.src.ID, guest.Email, "view", time.Now().Add(time.Hour)))
	tok := content.Sign(e.key, content.Token{PageID: e.src.ID, Version: 1, UserID: guest.ID, Shell: true, Exp: time.Now().Add(time.Hour)})
	for _, p := range []string{"p1", "p2"} {
		e.ok(t, e.readerSess, p, "pho")
		if status, body := e.call(t, contentHost, "POST", "/t/"+tok+"/_live/polls", "", `{"act":"vote","block":"`+p+`","poll":`+e.shown(t, p)+`,"choices":["pho"]}`); status != http.StatusOK {
			t.Fatalf("a guest's vote = %d %s", status, body)
		}
	}
	e.must(t, e.a.store.RemoveAllowed(e.ctx, e.reader.Email))
	admin := e.owner
	admin.IsAdmin = true
	e.must(t, e.a.pages.RevokeGuestEverywhere(e.ctx, admin, guest.Email))
	if r := e.see(t, e.ownerSess, "p1"); r.Result.Voters != 0 {
		t.Errorf("named votes stayed: %+v", r.Result)
	}
	if r := e.see(t, e.ownerSess, "p2"); r.Result.Voters != 2 {
		t.Errorf("an anonymous total moved, which tells what the removed person chose: %+v", r.Result)
	}
	e.must(t, e.a.pages.Delete(e.ctx, e.owner, e.src.ID))
	if _, err := e.a.pages.PurgeTrash(e.ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := e.stored(t); got != "" {
		t.Errorf("votes of a purged page: %s", got)
	}
}

func TestASharedPollIsOnePollAtItsSource(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", "")
	e.must(t, e.write(t, e.owner, e.host.ID, sharedOp("x1", "a5", e.src.ID, "p1")))
	if status, body := e.act(t, e.readerSess, e.host.ID, `{"act":"vote","block":"p1","source":"`+e.src.ID+`","poll":`+newPoll("")+`,"choices":["pho"]}`); status != http.StatusOK {
		t.Fatalf("vote through a shared block = %d %s", status, body)
	}
	if r := e.see(t, e.readerSess, "p1"); r.Result == nil || r.Result.Counts["pho"] != 1 {
		t.Errorf("at the source = %+v", r)
	}
	tok := e.frameToken(t, e.readerSess, e.host.ID)
	if status, _, out := e.read(t, tok, "?source="+e.src.ID); status != http.StatusOK || out.Polls["p1"].Result == nil {
		t.Errorf("through the host = %d %+v", status, out)
	}
	if _, body := e.call(t, contentHost, "GET", "/t/"+tok+"/_live/computed", "", ""); !strings.Contains(body, `"id":"p1"`) {
		t.Errorf("the reader cannot tell which poll the shared block shows: %s", body)
	}
	other := e.doc(t, "Khác", "x")
	e.share(t, e.owner, other.ID, e.reader, pages.RoleView)
	for name, c := range map[string][2]string{"no access to the source": {e.outsideSess, e.host.ID}, "a page that shows no block of it": {e.readerSess, other.ID}} {
		if status, body, _ := e.read(t, e.frameToken(t, c[0], c[1]), "?source="+e.src.ID); status != http.StatusForbidden || strings.Contains(body, "pho") {
			t.Errorf("%s: %d %s", name, status, body)
		}
	}
	if status, _, _ := e.read(t, e.publicToken(t, e.host.ID), "?source="+e.src.ID); status != http.StatusForbidden {
		t.Errorf("a public reader reads a source: %d", status)
	}
}

func TestVoteSignalsCarryNothingAndReachOnlyThoseWhoMaySee(t *testing.T) {
	e := newPollEnv(t)
	join := func(u auth.User, public bool) *live.Client {
		c := live.NewClient(live.Author{ID: u.ID}, false, public)
		t.Cleanup(e.a.hub.Subscribe(e.src.ID, c))
		return c
	}
	drain := func(c *live.Client, wait time.Duration) (n int) {
		for end := time.After(wait); ; {
			select {
			case ev := <-c.Events():
				if ev.Name == "polls" {
					if n++; string(ev.Data) != "{}" || ev.Public != nil {
						t.Errorf("signal carries %s %s", ev.Data, ev.Public)
					}
				}
			case <-end:
				return n
			}
		}
	}
	e.put(t, "p1", "")
	voter, author, public := join(e.reader, false), join(e.owner, false), join(auth.User{}, true)
	polls := doc.NewPolls(e.db, "", "", time.Now, e.a.hub, func(string) []string { return nil }, nil)
	for i := range 100 {
		_, err := polls.Act(e.ctx, live.PollAsk{Page: e.src.ID, UID: e.reader.ID}, live.PollAct{Act: "vote", Block: "p1", Choices: []string{[]string{"pho", "bun"}[i%2]}, Poll: json.RawMessage(newPoll(""))})
		e.must(t, err)
	}
	if n := drain(author, time.Second); n != 0 {
		t.Errorf("a reader who may not see results was told of votes %d times", n)
	}
	if n := drain(public, 10*time.Millisecond); n != 0 {
		t.Errorf("a public reader was told %d times", n)
	}
	if n := drain(voter, 10*time.Millisecond); n < 100 || n > 102 {
		t.Errorf("the voter's own pages were told %d times", n)
	}
	e.put(t, "p2", `,"show":"now"`)
	for range 100 {
		_, err := polls.Act(e.ctx, live.PollAsk{Page: e.src.ID, UID: e.reader.ID}, live.PollAct{Act: "vote", Block: "p2", Choices: []string{"pho"}, Poll: json.RawMessage(newPoll(`,"show":"now"`))})
		e.must(t, err)
	}
	if n := drain(author, 3*time.Second); n < 1 || n > 3 {
		t.Errorf("a burst of votes told a reader %d times", n)
	}
}

func TestAHiddenAnonymousVoteLeaksNowhere(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"anon":1,"show":"closed","public":1`)
	e.ok(t, e.readerSess, "p1", "bun")
	public := e.publicToken(t, e.src.ID)
	seen := map[string]string{}
	for name, tok := range map[string]string{"author": e.frameToken(t, e.ownerSess, e.src.ID), "public": public} {
		_, seen[name+" polls"], _ = e.read(t, tok, "")
		_, h := e.hello(t, tok, "stream")
		b, _ := json.Marshal(h["snapshot"])
		seen[name+" stream"] = string(b)
		_, seen[name+" page"] = e.call(t, contentHost, "GET", "/t/"+tok+"/", "", "")
	}
	_, seen["refusal"] = e.act(t, e.ownerSess, e.src.ID, `{"act":"vote","block":"p1","poll":`+e.shown(t, "p1")+`,"choices":["pho","bun"]}`)
	var audit sql.NullString
	e.must(t, e.db.QueryRow(`SELECT group_concat(action || COALESCE(details, '')) FROM audit_log WHERE action LIKE '%poll%' OR action LIKE '%vote%'`).Scan(&audit))
	seen["audit"] = audit.String
	seen["log of the page"] = func() string {
		var s sql.NullString
		e.must(t, e.db.QueryRow(`SELECT group_concat(data) FROM live_records WHERE page_id = ? AND updated_by = ?`, e.src.ID, e.reader.ID).Scan(&s))
		return s.String
	}()
	for where, s := range seen {
		for _, secret := range []string{"voters", "counts", `"result"`, "Chi Reader", e.reader.Email} {
			if strings.Contains(s, secret) {
				t.Errorf("%s holds %s: %s", where, secret, s)
			}
		}
	}
	if audit.String != "" {
		t.Errorf("the audit log tells of a vote: %s", audit.String)
	}
}

func TestAnOldTabKeepsThePollWhole(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", "")
	e.ok(t, e.readerSess, "p1", "pho")
	seen := int64(1)
	poll := func() string {
		v, err := e.a.liveSrv.View(context.Background(), e.owner.ID, e.src.ID, doc.Kind.Name)
		e.must(t, err)
		for _, b := range doc.Load(v.Records).Blocks() {
			if b.ID == "p1" {
				data, _ := doc.Marshal(b.Poll)
				return string(data) + "|" + doc.PlainText(b.Runs)
			}
		}
		return "gone"
	}
	want := poll()
	base := map[string]json.RawMessage{"runs": json.RawMessage(`[{"t":"Ăn gì?\n- Phở\n- Bún\n- Cơm"}]`)}
	for name, op := range map[string]live.Op{
		"types":     {Op: "patch", Coll: "blocks", ID: "p1", Fields: map[string]json.RawMessage{"runs": json.RawMessage(`[{"t":"Ăn gì?\n- Phở bò\n- Bún\n- Cơm"}]`)}, Base: base, OpID: "o1"},
		"splits":    {Op: "split", Coll: "blocks", ID: "p1", To: "n1", Offset: 6, Base: base, Data: json.RawMessage(`{"at":"a8","type":"paragraph"}`), OpID: "o2", Seen: &seen},
		"joins":     {Op: "join", Coll: "blocks", ID: "p1", To: "b1", OpID: "o3", Seen: &seen},
		"joins to":  {Op: "join", Coll: "blocks", ID: "b8", To: "p1", OpID: "o4", Seen: &seen},
		"retypes":   patch("p1", `{"type":"heading","level":2,"checked":null,"tone":null,"lang":null,"fold":null,"who":null,"due":null}`),
		"suggests":  {Op: "patch", Coll: "blocks", ID: "p1", Fields: map[string]json.RawMessage{"runs": json.RawMessage(`[{"t":"Ăn gì?\n- Phở\n- Bún\n- Cơm"},{"t":"x","s":"s1","k":"+"}]`)}, Base: base, OpID: "o5"},
		"calls out": patch("p1", `{"tone":"note"}`),
	} {
		err := e.write(t, e.owner, e.src.ID, op)
		if got := poll(); got != want {
			t.Errorf("an old tab that %s leaves %s (%v)", name, got, err)
		}
	}
	if e.see(t, e.readerSess, "p1").Result.Counts["pho"] != 1 {
		t.Error("the vote was lost")
	}
}

func (e pollEnv) mcp(t *testing.T, u auth.User) func(tool string, args any) (string, bool) {
	t.Helper()
	key, _, err := apikey.NewService(e.db, e.a.store, time.Now).CreateScoped(e.ctx, u.ID, "k", apikey.ScopeFull)
	e.must(t, err)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(e.ctx,
		&mcp.StreamableClientTransport{Endpoint: e.srv.URL + "/mcp", HTTPClient: &http.Client{Transport: keyTransport(key)}}, nil)
	e.must(t, err)
	t.Cleanup(func() { cs.Close() })
	return func(tool string, args any) (string, bool) {
		t.Helper()
		res, err := cs.CallTool(e.ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		e.must(t, err)
		var text strings.Builder
		for _, c := range res.Content {
			if c, ok := c.(*mcp.TextContent); ok {
				text.WriteString(c.Text)
			}
		}
		return text.String(), res.IsError
	}
}

func TestToolsReadAndWritePolls(t *testing.T) {
	e := newPollEnv(t)
	call := e.mcp(t, e.owner)
	write := func(op string) (string, bool) {
		t.Helper()
		time.Sleep(20 * time.Millisecond)
		return call("doc_write", json.RawMessage(`{"id":"`+e.src.ID+`","ops":[`+op+`]}`))
	}
	if out, bad := write(`{"insert":{"type":"quote","first":true,"poll":{"question":"Ăn gì?","choices":[{"text":"Phở"},{"text":"Bún"}],"anonymous":true,"closes":"2099-01-01T00:00:00Z"}}}`); bad {
		t.Fatal(out)
	}
	at := func() doc.Block {
		t.Helper()
		v, err := e.a.liveSrv.View(e.ctx, e.owner.ID, e.src.ID, doc.Kind.Name)
		e.must(t, err)
		for _, b := range doc.Load(v.Records).Blocks() {
			if b.Poll != nil {
				return b
			}
		}
		t.Fatal("no poll")
		return doc.Block{}
	}
	p := at()
	e.ok(t, e.readerSess, p.ID, p.Poll.Choices[1].ID)
	out, _ := call("doc_read", map[string]any{"id": e.src.ID})
	if !strings.Contains(out, `"question":"Ăn gì?"`) || !strings.Contains(out, `[!POLL anonymous closes=2099-01-01T00:00:00Z]`) {
		t.Errorf("doc_read = %s", out)
	}
	for _, secret := range []string{`"votes"`, `"voters"`, `"voted_by"`, "Reader"} {
		if strings.Contains(out, secret) {
			t.Errorf("hidden results reached doc_read: %s", secret)
		}
	}
	choices := func(extra string) string {
		return fmt.Sprintf(`{"update":{"id":%q,"poll":{"question":"Ăn gì?","choices":[{"id":%q,"text":"Bún chả"},{"text":"Phở"}%s],"anonymous":true,"closes":"2099-01-01T00:00:00Z"}`, p.ID, p.Poll.Choices[1].ID, extra)
	}
	if out, bad := write(choices("") + `}}`); bad {
		t.Fatal(out)
	}
	if q := at(); q.Poll.Choices[0].ID != p.Poll.Choices[1].ID || q.Poll.Choices[1].ID != p.Poll.Choices[0].ID {
		t.Errorf("ids moved: %+v, were %+v", q.Poll, p.Poll)
	}
	if out, _ := call("doc_read", map[string]any{"id": e.src.ID}); strings.Contains(out, `"voters"`) || !strings.Contains(out, `"edited":true`) {
		t.Errorf("an author without a vote reads %s", out)
	}
	for name, op := range map[string]string{
		"another choice":     choices(`,{"text":"Cơm"}`) + `}}`,
		"anonymity off":      strings.Replace(choices(""), `"anonymous":true,`, "", 1) + `}}`,
		"text":               fmt.Sprintf(`{"update":{"id":%q,"text":"x"}}`, p.ID),
		"another type":       fmt.Sprintf(`{"update":{"id":%q,"type":"paragraph"}}`, p.ID),
		"markdown, no names": `{"markdown":{"mode":"replace","text":"> [!POLL]\n> Ăn gì?\n> - Phở\n> - Bún chả"}}`,
	} {
		if out, bad := write(op); !bad {
			t.Errorf("%s was taken: %s", name, out)
		}
	}
	if out, bad := write(`{"markdown":{"mode":"replace","text":"# Mới\n\n> [!POLL anonymous closes=2099-01-01T00:00:00Z]\n> Ăn gì?\n> - Phở\n> - Bún chả"}}`); bad {
		t.Fatal(out)
	}
	if q := at(); q.ID != p.ID || !strings.Contains(e.stored(t), p.Poll.Choices[1].ID) || q.Poll.Choices[1].ID != p.Poll.Choices[1].ID {
		t.Errorf("a rewritten text lost the poll: %+v", q)
	}
	if out, bad := write(choices(`,{"text":""}`) + `,"clear_votes":true}}`); !bad || e.stored(t) == "" {
		t.Errorf("a refused write cleared the votes: %s", out)
	}
	if out, bad := write(choices(`,{"text":"Cơm"}`) + `,"clear_votes":true}}`); bad || e.stored(t) != "" {
		t.Errorf("clear = %s, left %q", out, e.stored(t))
	}
}
