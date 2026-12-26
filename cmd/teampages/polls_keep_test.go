package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/doc"
)

func (e pollEnv) snapshot(t *testing.T) int64 {
	t.Helper()
	time.Sleep(120 * time.Millisecond)
	if status, body := e.call(t, contentHost, "POST", "/t/"+e.tokens(t, e.ownerSess, e.src.ID)["live"]+"/_live/checkpoint", "", "{}"); status >= 300 {
		t.Fatalf("checkpoint = %d %s", status, body)
	}
	list, err := e.a.liveSrv.History(e.ctx, e.owner.ID, e.src.ID)
	if err != nil || len(list) == 0 {
		t.Fatalf("history = %v %v", list, err)
	}
	return list[0].ID
}

func (e pollEnv) para(t *testing.T, id, text string) {
	t.Helper()
	time.Sleep(120 * time.Millisecond)
	e.must(t, e.write(t, e.owner, e.src.ID, live.Op{Op: "set", Coll: "blocks", ID: id, Data: json.RawMessage(fmt.Sprintf(`{"at":"a8","type":"paragraph","runs":[{"t":%q}]}`, text))}))
}

func (e pollEnv) text(t *testing.T, id string) string {
	t.Helper()
	v, err := e.a.liveSrv.View(e.ctx, e.owner.ID, e.src.ID, doc.Kind.Name)
	e.must(t, err)
	for _, b := range doc.Load(v.Records).Blocks() {
		if b.ID == id {
			return doc.PlainText(b.Runs)
		}
	}
	return ""
}

func TestARestoreKeepsAPollWithVotesAndRestoresTheRest(t *testing.T) {
	other := `{"q":"Hỏi cũ?","show":"now","choices":[{"id":"x","t":"X"},{"id":"y","t":"Y"}]}`
	for _, c := range []struct {
		name    string
		before  func(e pollEnv)
		between func(e pollEnv)
		live    bool
	}{
		{"other choices", func(e pollEnv) { e.must(t, e.change(t, "p1", other)) }, nil, true},
		{"no poll yet", func(e pollEnv) { e.must(t, e.write(t, e.owner, e.src.ID, remove("p1"))) }, nil, true},
		{"a paragraph", func(e pollEnv) {
			e.must(t, e.write(t, e.owner, e.src.ID, remove("p1")))
			e.para(t, "p1", "chữ cũ")
		}, nil, true},
		{"older words that would fit", func(e pollEnv) {
			e.must(t, e.change(t, "p1", strings.Replace(newPoll(`,"show":"now"`), "Phở", "Phở cũ", 1)))
		}, nil, true},
		{"other choices, deleted meanwhile", func(e pollEnv) { e.must(t, e.change(t, "p1", other)) },
			func(e pollEnv) { e.must(t, e.write(t, e.owner, e.src.ID, remove("p1"))) }, true},
		{"no poll yet, deleted meanwhile", func(e pollEnv) { e.must(t, e.write(t, e.owner, e.src.ID, remove("p1"))) },
			func(e pollEnv) { e.must(t, e.write(t, e.owner, e.src.ID, remove("p1"))) }, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newPollEnv(t)
			e.put(t, "p1", `,"show":"now"`)
			e.para(t, "text", "trước")
			c.before(e)
			snap := e.snapshot(t)
			time.Sleep(120 * time.Millisecond)
			if e.text(t, "p1") != "" {
				e.must(t, e.write(t, e.owner, e.src.ID, remove("p1")))
			}
			e.put(t, "p1", `,"show":"closed"`)
			e.para(t, "text", "sau")
			e.ok(t, e.readerSess, "p1", "pho")
			want := e.shown(t, "p1")
			if c.between != nil {
				c.between(e)
			}
			time.Sleep(120 * time.Millisecond)
			got, err := e.a.liveSrv.Restore(e.ctx, e.owner.ID, e.src.ID, snap)
			e.must(t, err)
			if !c.live {
				want = "null"
			}
			if e.text(t, "text") != "trước" || e.shown(t, "p1") != want || !strings.Contains(e.stored(t), "p1:") {
				t.Errorf("text %q, poll %s, votes %q", e.text(t, "text"), e.shown(t, "p1"), e.stored(t))
			}
			if c.live != slices.Equal(got.Kept, []string{"Ăn gì?"}) {
				t.Errorf("kept = %q", got.Kept)
			}
		})
	}
}

func TestEveryRestoreNamesTheKeptPoll(t *testing.T) {
	setup := func(t *testing.T) (pollEnv, int64) {
		e := newPollEnv(t)
		e.para(t, "text", "trước")
		snap := e.snapshot(t)
		e.put(t, "p1", "")
		e.para(t, "text", "sau")
		e.ok(t, e.readerSess, "p1", "pho")
		return e, snap
	}
	t.Run("API", func(t *testing.T) {
		e, snap := setup(t)
		status, body := e.call(t, appHost, "POST", fmt.Sprintf("/api/v1/pages/%s/history/%d/restore", e.src.ID, snap), e.ownerSess, "")
		if status != http.StatusOK || !strings.Contains(body, `"kept_polls":["Ăn gì?"]`) || e.text(t, "text") != "trước" {
			t.Errorf("restore = %d %s", status, body)
		}
	})
	t.Run("web", func(t *testing.T) {
		e, snap := setup(t)
		r := httptest.NewRequest("POST", fmt.Sprintf("/a/%s/history/%d/restore", e.src.ID, snap), strings.NewReader(url.Values{"csrf": {auth.CSRFToken(e.key, e.ownerSess)}}.Encode()))
		r.Host = appHost
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("HX-Request", "true")
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: e.ownerSess})
		w := httptest.NewRecorder()
		e.a.handler.ServeHTTP(w, r)
		if body := w.Body.String(); w.Code != http.StatusOK || !strings.Contains(body, "giữ nguyên") || !strings.Contains(body, "Ăn gì?") || e.text(t, "text") != "trước" {
			t.Errorf("restore = %d %s", w.Code, body)
		}
	})
	t.Run("MCP", func(t *testing.T) {
		e, snap := setup(t)
		call := e.mcp(t, e.owner)
		if out, bad := call("live_restore", map[string]any{"id": e.src.ID, "snapshot": snap}); bad || !strings.Contains(out, `"kept_polls":["Ăn gì?"]`) || e.stored(t) == "" {
			t.Errorf("restore = %s, stored %q", out, e.stored(t))
		}
	})
}

func TestADraftPublishesAroundAPollWithVotes(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"closed"`)
	e.para(t, "text", "trước")
	if _, err := e.a.liveSrv.DraftStart(e.ctx, e.owner.ID, e.src.ID); err != nil {
		t.Fatal(err)
	}
	ops := []live.Op{patch("p1", `{"poll":`+newPoll(`,"show":"now"`)+`}`), patch("text", `{"runs":[{"t":"nháp"}]}`)}
	if _, err := e.a.liveSrv.DraftWrite(e.ctx, e.owner.ID, e.src.ID, ops); err != nil {
		t.Fatal(err)
	}
	e.ok(t, e.readerSess, "p1", "pho")
	want := e.shown(t, "p1")
	for _, picks := range []map[string]live.DraftPick{nil, {"p1": {Pick: "ours"}}} {
		time.Sleep(220 * time.Millisecond)
		_, _, err := e.a.liveSrv.DraftPublish(e.ctx, e.owner.ID, e.src.ID, picks)
		var ce *live.DraftConflictError
		if !errors.As(err, &ce) || len(ce.Conflicts) != 1 || ce.Conflicts[0].ID != "p1" || ce.Conflicts[0].Kind != "votes" || !strings.Contains(ce.Conflicts[0].Theirs, "Ăn gì?") {
			t.Fatalf("publish with %v = %+v", picks, err)
		}
		if e.text(t, "text") != "trước" {
			t.Error("a conflict published a part of the draft")
		}
	}
	time.Sleep(220 * time.Millisecond)
	if _, _, err := e.a.liveSrv.DraftPublish(e.ctx, e.owner.ID, e.src.ID, map[string]live.DraftPick{"p1": {Pick: "theirs"}}); err != nil {
		t.Fatal(err)
	}
	if e.text(t, "text") != "nháp" || e.shown(t, "p1") != want || e.stored(t) == "" {
		t.Errorf("published text %q, poll %s, votes %q", e.text(t, "text"), e.shown(t, "p1"), e.stored(t))
	}
}

func TestVotesOfAPollThatIsGoneCanBeCleared(t *testing.T) {
	for name, after := range map[string]func(e pollEnv, t *testing.T){
		"deleted":     func(e pollEnv, t *testing.T) {},
		"a paragraph": func(e pollEnv, t *testing.T) { e.para(t, "p1", "chữ") },
	} {
		t.Run(name, func(t *testing.T) {
			e := newPollEnv(t)
			e.put(t, "p1", `,"show":"closed"`)
			e.ok(t, e.readerSess, "p1", "pho")
			e.must(t, e.write(t, e.owner, e.src.ID, remove("p1")))
			after(e, t)
			next := newPoll(`,"show":"now"`)
			h := e.held(t, e.ownerSess, "p1", next)
			if !h.Held || h.Fits || h.Round == "" {
				t.Fatalf("held = %+v", h)
			}
			if status, _ := e.act(t, e.readerSess, e.src.ID, `{"act":"held","block":"p1"}`); status != http.StatusForbidden {
				t.Errorf("a viewer learns of the votes: %d", status)
			}
			if status, _ := e.clear(t, "p1", "other", "null", "null"); status != http.StatusConflict || e.stored(t) == "" {
				t.Errorf("another round cleared the votes: %d", status)
			}
			if status, body := e.clear(t, "p1", h.Round, "null", "null"); status != http.StatusOK || e.stored(t) != "" {
				t.Fatalf("clear = %d %s", status, body)
			}
			time.Sleep(120 * time.Millisecond)
			e.put(t, "p1", `,"show":"now"`)
			if got := e.audits(t); got != `poll_clear{"block":"p1"}` {
				t.Errorf("audit = %s", got)
			}
		})
	}
}

func TestEveryoneIsToldThatVotesWereCleared(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"closed","public":1`)
	public := e.publicToken(t, e.src.ID)
	e.ok(t, e.readerSess, "p1", "pho")
	cleared := func() []int64 {
		t.Helper()
		var out []int64
		for _, tok := range []string{e.frameToken(t, e.readerSess, e.src.ID), public} {
			_, body, got := e.read(t, tok, "")
			if strings.Contains(body, "Anh Owner") {
				t.Errorf("names who cleared: %s", body)
			}
			out = append(out, got.Polls["p1"].Cleared)
		}
		return out
	}
	if got := cleared(); got[0] != 0 || got[1] != 0 {
		t.Errorf("before = %v", got)
	}
	if status, body := e.clear(t, "p1", e.held(t, e.ownerSess, "p1", "").Round, e.shown(t, "p1"), "null"); status != http.StatusOK {
		t.Fatalf("clear = %d %s", status, body)
	}
	if got := cleared(); time.Now().Unix()-got[0] > 60 || got[1] != got[0] {
		t.Errorf("after = %v", got)
	}
	age := func(d time.Duration) {
		t.Helper()
		_, err := e.db.Exec(`UPDATE poll_cleared SET at = ?`, time.Now().Add(-d).Unix())
		e.must(t, err)
	}
	age(30 * 24 * time.Hour)
	if got := cleared(); got[0] == 0 {
		t.Error("the notice went before a new vote")
	}
	time.Sleep(220 * time.Millisecond)
	e.ok(t, e.readerSess, "p1", "pho")
	if got := cleared(); got[0] != 0 {
		t.Errorf("an old notice stays beside new votes: %v", got)
	}
	age(24 * time.Hour)
	if got := cleared(); got[0] == 0 {
		t.Error("the first new vote hid a fresh notice at once")
	}
}

func TestWordsThatLookTheSameAreTheSame(t *testing.T) {
	e := newPollEnv(t)
	e.put(t, "p1", `,"show":"now"`)
	e.ok(t, e.readerSess, "p1", "pho")
	swap := func(a, b string) string {
		return fmt.Sprintf(`{"q":"Ăn gì?","show":"now","choices":[{"id":"pho","t":%q},{"id":"bun","t":%q},{"id":"com","t":"Cơm"}]}`, a, b)
	}
	for name, words := range map[string][2]string{
		"combining marks": {"Bu\u0301n", "Pho\u031b\u0309"}, "marks in another order": {"Bún mới", "Pho\u0309\u031b"},
		"half composed": {"Bún mới", "Ph\u01a1\u0309"}, "a zero width space": {"B\u200bún", "Phở\u2060"}, "blank letters": {"Bún\u3164", "Xôi"},
		"a variation selector": {"Bún\ufe0f", "Xôi"}, "spaces and case": {" BÚN\u00a0", "Xôi"},
	} {
		if err := e.change(t, "p1", swap(words[0], words[1])); !isRefused(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
	e.must(t, e.change(t, "p1", swap("Phở", "Bùn")))
	for name, words := range map[string][2]string{"twice the same": {"Phở", "Pho\u031b\u0309"}, "nothing to see": {"Phở", "\u200b"}} {
		op := live.Op{Op: "set", Coll: "blocks", ID: "p2", Data: json.RawMessage(`{"at":"a9","type":"quote","poll":` + swap(words[0], words[1]) + `}`)}
		time.Sleep(120 * time.Millisecond)
		if err := e.write(t, e.owner, e.src.ID, op); !isRefused(err) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPublicReadersLearnNothingOfHiddenVotes(t *testing.T) {
	e := newPollEnv(t)
	public := e.publicToken(t, e.src.ID)
	for id, show := range map[string]string{"hidden": "closed", "open": "now"} {
		settings := fmt.Sprintf(`,"public":1,"show":%q`, show)
		e.put(t, id, settings)
		time.Sleep(220 * time.Millisecond)
		e.ok(t, e.readerSess, id, "pho")
		e.must(t, e.change(t, id, strings.Replace(newPoll(settings), "Phở", "Phở bò", 1)))
	}
	_, _, out := e.read(t, public, "")
	if out.Polls["hidden"].Edited || !out.Polls["open"].Edited {
		t.Errorf("public: hidden %v, open %v", out.Polls["hidden"].Edited, out.Polls["open"].Edited)
	}
	if !e.see(t, e.readerSess, "hidden").Edited {
		t.Error("a member is not told")
	}
}

func TestAToolMayDeleteAParagraphThatOnceWasAPoll(t *testing.T) {
	for _, tool := range []string{"doc_write", "live_restore"} {
		t.Run(tool, func(t *testing.T) {
			e := newPollEnv(t)
			e.para(t, "text", "trước")
			in := map[string]any{"id": e.src.ID}
			if tool == "doc_write" {
				in["ops"] = []any{map[string]any{"delete": "p1"}}
			} else {
				in["snapshot"] = e.snapshot(t)
			}
			e.put(t, "p1", "")
			e.ok(t, e.readerSess, "p1", "pho")
			e.must(t, e.write(t, e.owner, e.src.ID, remove("p1")))
			e.para(t, "p1", "chữ")
			time.Sleep(120 * time.Millisecond)
			if out, bad := e.mcp(t, e.owner)(tool, in); bad || e.text(t, "p1") != "" || e.stored(t) == "" {
				t.Errorf("%s, text %q, votes %q", out, e.text(t, "p1"), e.stored(t))
			}
		})
	}
}
