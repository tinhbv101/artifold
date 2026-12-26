package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/content"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
)

func (e pollEnv) change(t *testing.T, id, poll string) error {
	t.Helper()
	time.Sleep(120 * time.Millisecond)
	return e.write(t, e.owner, e.src.ID, patch(id, `{"poll":`+poll+`}`))
}

func (e pollEnv) held(t *testing.T, sess, block, next string) (out struct {
	Held, Fits bool
	Round      string
}) {
	t.Helper()
	body := fmt.Sprintf(`{"act":"held","block":%q}`, block)
	if next != "" {
		body = fmt.Sprintf(`{"act":"held","block":%q,"next":%s}`, block, next)
	}
	time.Sleep(220 * time.Millisecond)
	status, got := e.act(t, sess, e.src.ID, body)
	if status != http.StatusOK || json.Unmarshal([]byte(got), &out) != nil {
		t.Fatalf("held = %d %s", status, got)
	}
	return out
}

func (e pollEnv) clear(t *testing.T, block, round, saw, next string) (int, string) {
	t.Helper()
	time.Sleep(220 * time.Millisecond)
	return e.act(t, e.ownerSess, e.src.ID, fmt.Sprintf(`{"act":"clear","block":%q,"round":%q,"poll":%s,"next":%s}`, block, round, saw, next))
}

func (e pollEnv) audits(t *testing.T) string {
	t.Helper()
	var got string
	e.must(t, e.db.QueryRow(`SELECT COALESCE(group_concat(action || details, ' '), '') FROM (SELECT action, details FROM audit_log WHERE action LIKE 'poll%' ORDER BY id)`).Scan(&got))
	return got
}

func isRefused(err error) bool {
	var refused *live.RefusedError
	return errors.As(err, &refused)
}

func TestAVoteCountsOnlyForThePollTheVoterSaw(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"anon":1,"show":"now"`)
	seen := e.shown(t, "p1")
	e.must(t, e.change(t, "p1", newPoll(`,"show":"now"`)))
	if status, body := e.voteSeeing(t, e.readerSess, "p1", seen, "pho"); status != http.StatusConflict || !strings.Contains(body, "vừa thay đổi") || e.stored(t) != "" {
		t.Errorf("a vote on an anonymous poll was taken with a name: %d %s, stored %q", status, body, e.stored(t))
	}
	now := e.shown(t, "p1")
	for name, saw := range map[string]string{
		"nothing": "null", "not a poll": `"x"`,
		"other question": strings.Replace(now, "Ăn gì?", "Uống gì?", 1),
		"other words":    strings.Replace(now, "Phở", "Xôi", 1),
		"several":        strings.Replace(now, `"show"`, `"multi":1,"show"`, 1),
		"other results":  strings.Replace(now, `"now"`, `"closed"`, 1),
		"public":         strings.Replace(now, `"show":"now"`, `"show":"now","public":1`, 1),
		"other end":      strings.Replace(now, `"show":"now"`, `"show":"now","close":4000000000`, 1),
	} {
		time.Sleep(220 * time.Millisecond)
		if status, _ := e.voteSeeing(t, e.readerSess, "p1", saw, "pho"); status != http.StatusConflict || e.stored(t) != "" {
			t.Errorf("a voter who saw %s: %d, stored %q", name, status, e.stored(t))
		}
	}
	time.Sleep(220 * time.Millisecond)
	e.ok(t, e.readerSess, "p1", "pho")
	_, body, _ := e.read(t, e.frameToken(t, e.readerSess, e.src.ID), "")
	if !strings.Contains(body, `"poll":{"q":"Ăn gì?"`) {
		t.Errorf("the answer does not show the poll it is about: %s", body)
	}
}

func TestWhatAnEditorMayChangeUnderVotes(t *testing.T) {
	e := newPollEnv(t)
	now := time.Now().Unix()
	at := func(d int64) string { return fmt.Sprintf(`,"close":%d`, now+d) }
	for i, c := range []struct {
		name, was, next string
		ok              bool
	}{
		{"closed to now", `,"show":"closed"`, `,"show":"now"`, false},
		{"closed to voted", `,"show":"closed"`, ``, false},
		{"voted to now", ``, `,"show":"now"`, false},
		{"now to closed", `,"show":"now"`, `,"show":"closed"`, true},
		{"public on", ``, `,"public":1`, false},
		{"public off", `,"public":1`, ``, true},
		{"later", at(3600), at(7200), true},
		{"never", at(3600), ``, true},
		{"earlier", at(7200), at(3600), false},
		{"a first end", ``, at(3600), false},
		{"a first end, results shown", `,"show":"now"`, `,"show":"now"` + at(3600), true},
		{"earlier, results shown", `,"show":"now"` + at(7200), `,"show":"now"` + at(3600), false},
		{"close now", `,"show":"closed"`, `,"show":"closed"` + at(-1), true},
		{"anonymous off", `,"anon":1`, ``, false},
		{"anonymous on", ``, `,"anon":1`, true},
		{"several off", `,"multi":1`, ``, false},
		{"several on", ``, `,"multi":1`, true},
	} {
		id := fmt.Sprint("s", i)
		e.put(t, id, c.was)
		time.Sleep(220 * time.Millisecond)
		e.ok(t, e.readerSess, id, "pho")
		if h := e.held(t, e.ownerSess, id, newPoll(c.next)); !h.Held || h.Fits != c.ok {
			t.Errorf("%s: the editor is told %+v, want fits %v", c.name, h, c.ok)
		}
		if err := e.change(t, id, newPoll(c.next)); (err == nil) != c.ok || err != nil && !isRefused(err) {
			t.Errorf("%s: %v, want ok %v", c.name, err, c.ok)
		}
	}
	if got := e.audits(t); got != `poll_close{"block":"s12"}` {
		t.Errorf("audit = %s", got)
	}
	for name, next := range map[string]string{"opened again": `,"show":"closed"`, "a later end": `,"show":"closed"` + at(3600), "another end in the past": `,"show":"closed"` + at(-60)} {
		if err := e.change(t, "s12", newPoll(next)); !isRefused(err) {
			t.Errorf("a closed poll with votes %s: %v", name, err)
		}
	}
	e.put(t, "free", `,"show":"closed"`)
	if h := e.held(t, e.ownerSess, "free", newPoll(`,"show":"now"`)); h.Held || !h.Fits {
		t.Errorf("a poll without votes = %+v", h)
	}
	e.must(t, e.change(t, "free", newPoll(`,"show":"now","public":1`)))
}

func TestNoPathAroundThePollTheVotersSaw(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"now"`)
	if status, body := e.call(t, contentHost, "POST", "/t/"+e.tokens(t, e.ownerSess, e.src.ID)["live"]+"/_live/checkpoint", "", "{}"); status >= 300 {
		t.Fatalf("checkpoint = %d %s", status, body)
	}
	list, err := e.a.liveSrv.History(e.ctx, e.owner.ID, e.src.ID)
	if err != nil || len(list) == 0 {
		t.Fatalf("history = %v %v", list, err)
	}
	e.must(t, e.change(t, "p1", newPoll(`,"show":"closed"`)))
	want := e.shown(t, "p1")
	e.ok(t, e.readerSess, "p1", "pho")
	if _, err := e.a.liveSrv.Restore(e.ctx, e.owner.ID, e.src.ID, list[0].ID); err != nil || e.shown(t, "p1") != want {
		t.Errorf("a restore opened hidden results: %v, %s", err, e.shown(t, "p1"))
	}
	e.must(t, e.write(t, e.owner, e.src.ID, remove("p1")))
	for name, poll := range map[string]string{
		"results": newPoll(`,"show":"now"`), "question and choices": `{"q":"Khác?","show":"closed","choices":[{"id":"pho","t":"Có"},{"id":"moi","t":"Không"}]}`,
	} {
		op := live.Op{Op: "set", Coll: "blocks", ID: "p1", Data: json.RawMessage(`{"at":"a7","type":"quote","poll":` + poll + `}`)}
		time.Sleep(120 * time.Millisecond)
		if err := e.write(t, e.owner, e.src.ID, op); !isRefused(err) {
			t.Errorf("made again with other %s: %v", name, err)
		}
	}
	e.put(t, "p1", `,"show":"closed"`)
	if e.shown(t, "p1") != want || !strings.Contains(e.stored(t), "p1:") {
		t.Errorf("undo of the deletion lost the votes: %s", e.stored(t))
	}
	time.Sleep(220 * time.Millisecond)
	e.ok(t, e.readerSess, "p1")
	if err := e.change(t, "p1", newPoll(`,"show":"now"`)); !isRefused(err) {
		t.Errorf("a withdrawn vote let the record go: %v", err)
	}
	e.must(t, e.write(t, e.owner, e.src.ID, remove("p1")))
	if _, err := e.a.live.PurgeTombstones(e.ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	e.put(t, "p1", `,"show":"now"`)
	if h := e.held(t, e.ownerSess, "p1", ""); h.Held {
		t.Error("a purged poll kept its record")
	}
}

func TestCorrectedWordsShowAndNeverMoveVotes(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"now","public":1`)
	e.ok(t, e.readerSess, "p1", "pho")
	words := func(q, a, b, c string) string {
		return fmt.Sprintf(`{"q":%q,"show":"now","public":1,"choices":[{"id":"pho","t":%q},{"id":"bun","t":%q},{"id":"com","t":%q}]}`, q, a, b, c)
	}
	if _, body, _ := e.read(t, e.frameToken(t, e.readerSess, e.src.ID), ""); strings.Contains(body, "edited") {
		t.Errorf("marked before any change: %s", body)
	}
	e.must(t, e.change(t, "p1", `{"q":"Ăn gì?","show":"now","public":1,"choices":[{"id":"com","t":"Cơm"},{"id":"pho","t":"Phở"},{"id":"bun","t":"Bún"}]}`))
	if _, body, _ := e.read(t, e.frameToken(t, e.readerSess, e.src.ID), ""); strings.Contains(body, "edited") {
		t.Errorf("a new order is marked as new words: %s", body)
	}
	if err := e.change(t, "p1", words("Ăn gì?", "Bún", "Phở", "Cơm")); !isRefused(err) {
		t.Errorf("swapped words: %v", err)
	}
	e.must(t, e.change(t, "p1", words("Ăn gì?", "Phở bò", "Bún", "Cơm")))
	if err := e.change(t, "p1", words("Ăn gì?", "Xôi", "phở", "Cơm")); !isRefused(err) {
		t.Errorf("the first words of another choice: %v", err)
	}
	e.must(t, e.change(t, "p1", words("Ăn gì?", "Phở", "Bún", "Cơm")))
	for name, tok := range map[string]string{"reader": e.frameToken(t, e.readerSess, e.src.ID), "public": e.publicToken(t, e.src.ID)} {
		if _, body, out := e.read(t, tok, ""); !strings.Contains(body, `"edited":true`) || out.Polls["p1"].Result.Counts["pho"] != 1 {
			t.Errorf("%s is not told of the correction: %s", name, body)
		}
	}
	for i := range 30 {
		if err := e.change(t, "p1", words(fmt.Sprint("Hỏi ", i), fmt.Sprint("Phở ", i), "Bún", "Cơm")); err != nil {
			if i < 10 || !isRefused(err) {
				t.Errorf("correction %d: %v", i, err)
			}
			return
		}
	}
	t.Error("the record of old words has no limit")
}

func TestClearingAndSavingIsOneStepForWhatTheAuthorSaw(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"closed"`)
	saw, next := e.shown(t, "p1"), newPoll(`,"show":"now"`)
	e.ok(t, e.readerSess, "p1", "pho")
	h := e.held(t, e.ownerSess, "p1", next)
	for name, c := range map[string][3]string{
		"another round": {"other", saw, next}, "no round": {"", saw, next}, "another poll": {h.Round, newPoll(""), next},
		"an empty choice": {h.Round, saw, strings.Replace(next, "Phở", " ", 1)},
	} {
		if status, body := e.clear(t, "p1", c[0], c[1], c[2]); status < 400 || status >= 500 || e.stored(t) == "" || e.shown(t, "p1") != saw {
			t.Errorf("%s: %d %s, stored %q", name, status, body, e.stored(t))
		}
	}
	if status, body := e.clear(t, "p1", h.Round, saw, next); status != http.StatusOK || e.stored(t) != "" || !strings.Contains(e.shown(t, "p1"), `"show":"now"`) {
		t.Fatalf("clear and save = %d %s, stored %q, poll %s", status, body, e.stored(t), e.shown(t, "p1"))
	}
	if got := e.audits(t); got != `poll_clear{"block":"p1"}` {
		t.Errorf("audit = %s", got)
	}
	e.ok(t, e.readerSess, "p1", "bun")
	now := e.shown(t, "p1")
	for name, c := range map[string][3]string{"repeated": {h.Round, saw, next}, "the old round": {h.Round, now, next}, "clear only, the old round": {h.Round, now, "null"}} {
		if status, _ := e.clear(t, "p1", c[0], c[1], c[2]); status != http.StatusConflict || e.stored(t) == "" {
			t.Errorf("%s deleted a newer vote: %d", name, status)
		}
	}
	if status, _ := e.clear(t, "p1", e.held(t, e.ownerSess, "p1", "").Round, now, "null"); status != http.StatusOK || e.stored(t) != "" {
		t.Errorf("clear only = %d, stored %q", status, e.stored(t))
	}
	time.Sleep(220 * time.Millisecond)
	if status, _ := e.act(t, e.readerSess, e.src.ID, fmt.Sprintf(`{"act":"clear","block":"p1","poll":%s,"next":%s}`, now, next)); status != http.StatusForbidden {
		t.Errorf("a viewer saved a poll: %d", status)
	}
}

func TestToolsNeverDropVotesUnasked(t *testing.T) {
	e := newPollEnv(t)
	call := e.mcp(t, e.owner)
	send := func(tool, rest string) (string, bool) {
		t.Helper()
		time.Sleep(120 * time.Millisecond)
		return call(tool, json.RawMessage(`{"id":"`+e.src.ID+`",`+rest+`}`))
	}
	e.put(t, "p1", `,"show":"now"`)
	e.ok(t, e.readerSess, "p1", "pho")
	same := `{"question":"Ăn gì?","results":"now","choices":[{"id":"pho","text":"Phở"},{"id":"bun","text":"Bún"},{"id":"com","text":"Cơm"}]}`
	if out, bad := send("doc_write", `"ops":[{"update":{"id":"p1","poll":`+same+`}}]`); bad {
		t.Errorf("an unchanged poll is refused: %s", out)
	}
	renamed := `{"markdown":{"mode":"replace","text":"> [!POLL results=now]\n> Ăn gì nào?\n> - Phở\n> - Bún\n> - Cơm"}}`
	for name, rest := range map[string]string{
		"markdown": `"ops":[` + renamed + `]`, "delete": `"ops":[{"delete":"p1"}]`,
		"update": `"ops":[{"update":{"id":"p1","poll":` + strings.Replace(same, `,{"id":"com","text":"Cơm"}`, "", 1) + `}}]`,
	} {
		if out, bad := send("doc_write", rest); !bad || !strings.Contains(out, "clear_votes") || !strings.Contains(out, "p1") || e.stored(t) == "" {
			t.Errorf("%s: refused %v, says %s, stored %q", name, bad, out, e.stored(t))
		}
	}
	v, err := e.a.liveSrv.View(e.ctx, e.owner.ID, e.src.ID, doc.Kind.Name)
	e.must(t, err)
	blocks := doc.Load(v.Records).Blocks()
	plain := blocks[slices.IndexFunc(blocks, func(b doc.Block) bool { return b.Poll == nil })].ID
	if out, bad := send("doc_write", `"ops":[{"update":{"id":"`+plain+`","text":"chữ","clear_votes":true}}]`); bad || e.audits(t) != "" {
		t.Errorf("no votes, yet the log says %q (%s)", e.audits(t), out)
	}
	for _, step := range []string{`"action":"start"`, `"action":"write","ops":[{"delete":"p1"}]`} {
		if out, bad := send("doc_draft", step); bad {
			t.Fatal(out)
		}
	}
	if out, bad := send("doc_draft", `"action":"publish"`); !bad || !strings.Contains(out, "clear_votes") || e.stored(t) == "" {
		t.Errorf("a published draft dropped votes: %s", out)
	}
	if out, bad := send("doc_draft", `"action":"publish","picks":{"p1":{"pick":"theirs"}}`); bad || e.stored(t) == "" || e.shown(t, "p1") == "null" {
		t.Errorf("publish that keeps the poll = %s, stored %q", out, e.stored(t))
	}
	for _, step := range []string{`"action":"start"`, `"action":"write","ops":[{"delete":"p1"}]`} {
		if out, bad := send("doc_draft", step); bad {
			t.Fatal(out)
		}
	}
	if out, bad := send("doc_draft", `"action":"publish","clear_votes":true`); bad || e.stored(t) != "" {
		t.Errorf("publish with leave = %s, stored %q", out, e.stored(t))
	}
	e.put(t, "p2", `,"show":"now"`)
	time.Sleep(220 * time.Millisecond)
	e.ok(t, e.readerSess, "p2", "pho")
	if out, bad := send("doc_write", `"clear_votes":true,"ops":[`+renamed+`]`); bad || e.stored(t) != "" {
		t.Errorf("markdown with leave = %s, stored %q", out, e.stored(t))
	}
	if got := e.audits(t); got != `poll_clear{"block":"p1"} poll_clear{"block":"p2"}` {
		t.Errorf("audit = %s", got)
	}
}

func TestAPageShownInsideAnotherOffersNoVote(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"now"`)
	tok := content.Sign(e.key, content.Token{PageID: e.src.ID, Version: 1, UserID: e.reader.ID, View: true, Shell: true, Exp: time.Now().Add(time.Hour)})
	if status, _, out := e.read(t, tok, ""); status != http.StatusOK || !out.Polls["p1"].Open || out.Polls["p1"].Can {
		t.Errorf("offers a vote that would be refused: %d %+v", status, out.Polls["p1"])
	}
}

func TestResultsCountPeopleAndNameOnlySome(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "one", `,"show":"now"`)
	e.put(t, "many", `,"show":"now","multi":1`)
	e.ok(t, e.readerSess, "one", "pho")
	time.Sleep(220 * time.Millisecond)
	e.ok(t, e.readerSess, "many", "pho", "bun")
	if _, err := e.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 150)
		INSERT INTO users(email, name, created_at) SELECT 'v' || i || '@example.test', 'V' || i, 1 FROM n;
		INSERT INTO poll_votes(page_id, block_id, choice_id, user_id) SELECT ?1, 'one', 'pho', id FROM users WHERE email LIKE 'v%@example.test';
		INSERT INTO poll_votes(page_id, block_id, choice_id, user_id) SELECT ?1, 'many', 'pho', id FROM users WHERE email LIKE 'v%@example.test'`, e.src.ID); err != nil {
		t.Fatal(err)
	}
	for id, bun := range map[string]int{"one": 0, "many": 1} {
		r := e.see(t, e.ownerSess, id).Result
		if r.Voters != 151 || r.Counts["pho"] != 151 || r.Counts["bun"] != bun || len(r.Names["pho"]) != 100 {
			t.Errorf("%s = %d voters, %v, %d names", id, r.Voters, r.Counts, len(r.Names["pho"]))
		}
	}
}

func TestAToolRestoreDropsVotesOnlyWithLeave(t *testing.T) {
	for name, before := range map[string]live.Op{
		"no block":     {Op: "set", Coll: "blocks", ID: "other", Data: json.RawMessage(`{"at":"a8","type":"paragraph","runs":[{"t":"x"}]}`)},
		"another kind": {Op: "set", Coll: "blocks", ID: "p1", Data: json.RawMessage(`{"at":"a7","type":"paragraph","runs":[{"t":"x"}]}`)},
	} {
		t.Run(name, func(t *testing.T) {
			e := newPollEnv(t)
			call := e.mcp(t, e.owner)
			e.must(t, e.write(t, e.owner, e.src.ID, before))
			if status, body := e.call(t, contentHost, "POST", "/t/"+e.tokens(t, e.ownerSess, e.src.ID)["live"]+"/_live/checkpoint", "", "{}"); status >= 300 {
				t.Fatalf("checkpoint = %d %s", status, body)
			}
			list, err := e.a.liveSrv.History(e.ctx, e.owner.ID, e.src.ID)
			if err != nil || len(list) == 0 {
				t.Fatalf("history = %v %v", list, err)
			}
			e.put(t, "p1", "")
			e.ok(t, e.readerSess, "p1", "pho")
			in := map[string]any{"id": e.src.ID, "snapshot": list[0].ID}
			if out, bad := call("live_restore", in); bad || e.stored(t) == "" || e.shown(t, "p1") == "null" {
				t.Fatalf("restore dropped votes unasked: %v %s", bad, out)
			}
			e.share(t, e.owner, e.src.ID, e.reader, pages.RoleEdit)
			call = e.mcp(t, e.reader)
			in["clear_votes"] = true
			if out, bad := call("live_restore", in); bad || e.stored(t) != "" || e.audits(t) != `poll_clear{"block":"p1"}` {
				t.Errorf("restore with leave = %s, stored %q, audit %s", out, e.stored(t), e.audits(t))
			}
		})
	}
}
