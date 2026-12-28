package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/live/doc"
	"teampages/internal/pages"
)

func (e testEnv) decision(t *testing.T, page, id, text, folded string, who int64, day, status, newerPage, newerBlock string) {
	t.Helper()
	if _, err := e.db.Exec(`INSERT INTO doc_decisions(page_id, block_id, text, folded, who, day, status, newer_page, newer_block, changed_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 1)`,
		page, id, text, folded, who, day, status, newerPage, newerBlock); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?1, 1, 0, 0, 'doc') ON CONFLICT(page_id) DO UPDATE SET seq = 1;
		INSERT OR IGNORE INTO doc_decision_pages(page_id) VALUES (?1)`, page); err != nil {
		t.Fatal(err)
	}
}

func TestDecisionsPageListsWhatTheReaderCanOpen(t *testing.T) {
	e := newTestEnv(t)
	an, binh, chi := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com")
	open, secret := e.docPage(t, an, ""), e.docPage(t, an, "")
	if _, err := e.db.Exec(`UPDATE pages SET title = 'Kín đáo' WHERE id = ?`, secret.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(t.Context(), an.user, open.ID, "binh@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.decision(t, secret.ID, "s1", "Tăng lương", "tang luong", an.user.ID, "2026-12-28", "decided", "", "")
	e.decision(t, open.ID, "d1", "Dùng <b>SQLite</b>", "dung <b>sqlite</b>", binh.user.ID, "2026-12-20", "replaced", secret.ID, "s1")
	e.decision(t, open.ID, "d2", "Đề nghị mới", "de nghi moi", 0, "", "proposed", "", "")
	e.decision(t, open.ID, "d3", "Người đã đi", "nguoi da di", chi.user.ID, "2026-12-10", "decided", "", "")

	body := an.get("/decisions").Body.String()
	for _, want := range []string{"/a/" + secret.ID + "#block=s1", "/a/" + open.ID + "#block=d1", "28/12/2026", "Kín đáo"} {
		if !strings.Contains(body, want) {
			t.Errorf("the owner misses %q", want)
		}
	}
	w := binh.get("/decisions")
	body = w.Body.String()
	if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(body, secret.ID) || strings.Contains(body, "Kín đáo") || strings.Contains(body, "Tăng lương") || strings.Contains(body, "chi@example.com") {
		t.Errorf("a reader is told of others: %q", w.Header().Get("Cache-Control"))
	}
	if !strings.Contains(body, "Dùng &lt;b&gt;SQLite&lt;/b&gt;") || strings.Contains(body, "<b>SQLite") {
		t.Error("the text is not escaped")
	}
	for query, want := range map[string]string{
		"?q=de+NGHI": "d2", "?q=đề": "d2", "?status=replaced": "d1", "?status=proposed": "d2", "?who=" + fmt.Sprint(binh.user.ID): "d1", "?page=" + open.ID: "d1 d3 d2", "?q=zzz": "",
	} {
		got := binh.get("/decisions" + query).Body.String()
		for _, id := range []string{"d1", "d2", "d3"} {
			if strings.Contains(got, "#block="+id) != strings.Contains(want, id) {
				t.Errorf("%s: %s shown = %v", query, id, !strings.Contains(want, id))
			}
		}
	}
	same := func(name, a, b string) {
		t.Helper()
		strip := func(s string) string {
			return strings.NewReplacer(secret.ID, "X", "0-nothing", "X", fmt.Sprint(an.user.ID), "N", "987654", "N").Replace(s)
		}
		if x, y := strip(binh.get("/decisions?"+a).Body.String()), strip(binh.get("/decisions?"+b).Body.String()); cutToken(x) != cutToken(y) {
			t.Errorf("%s: a hidden one looks different from none", name)
		}
	}
	same("page", "page="+secret.ID, "page=0-nothing")
	same("person", "who="+fmt.Sprint(an.user.ID), "who=987654")

	if err := e.ps.InviteGuest(t.Context(), an.user, open.ID, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "guest@out.test")
	for _, path := range []string{"/decisions", "/decisions/find?q="} {
		if code := guest.get(path).Code; code != http.StatusNotFound {
			t.Errorf("a guest gets %d on %s", code, path)
		}
	}
	if body := chi.get("/decisions").Body.String(); strings.Contains(body, open.ID) || strings.Contains(body, "SQLite") {
		t.Error("a member without the page reads its decisions")
	}
	if _, err := e.db.Exec(`UPDATE users SET lang = 'en' WHERE id = ?`, binh.user.ID); err != nil {
		t.Fatal(err)
	}
	if body := binh.get("/decisions").Body.String(); !strings.Contains(body, "Dec 20, 2026") || !strings.Contains(body, "Decisions") {
		t.Error("the page is not in English")
	}
}

func cutToken(s string) string {
	for {
		i := strings.Index(s, `name="csrf"`)
		if i < 0 {
			return s
		}
		j := strings.Index(s[i:], ">")
		s = s[:i] + s[i+j:]
	}
}

func TestDecisionFindForTheEditor(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	open, secret := e.docPage(t, an, ""), e.docPage(t, an, "")
	if err := e.ps.SetShare(t.Context(), an.user, open.ID, "binh@example.com", pages.RoleView); err != nil {
		t.Fatal(err)
	}
	e.decision(t, secret.ID, "s1", "Tăng lương", "tang luong", 0, "", "decided", "", "")
	e.decision(t, open.ID, "d1", "Dùng SQLite", "dung sqlite", 0, "", "decided", "", "")
	find := func(c client, query string) doc.DecisionsJSON {
		t.Helper()
		w := c.get("/decisions/find" + query)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s = %d %s", query, w.Code, w.Body)
		}
		var out doc.DecisionsJSON
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	if got := find(binh, "?q="); len(got.Items) != 1 || got.Items[0].BlockID != "d1" {
		t.Errorf("search = %+v", got)
	}
	if got := find(an, "?link="+secret.ID+"%23s1&link="+open.ID+"%23zz"); len(got.Items) != 1 || !strings.HasSuffix(got.Items[0].URL, "/a/"+secret.ID+"#block=s1") {
		t.Errorf("one = %+v", got)
	}
	if w := an.get("/decisions/find?" + strings.Repeat("link=x%23y&", doc.MaxLinks+1)); w.Code != http.StatusBadRequest {
		t.Errorf("too many links = %d", w.Code)
	}
	if got := find(an, "?q=&except="+open.ID); len(got.Items) != 1 || got.Items[0].BlockID != "s1" {
		t.Errorf("without its own page = %+v", got)
	}
	attr := `data-decisions="/decisions/find?except=` + open.ID + `"`
	custom := e.docPage(t, an, "<script>fetch('/')</script>")
	if err := e.ps.InviteGuest(t.Context(), an.user, open.ID, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	lacksNone(t, "a reader's page", binh.get("/a/"+open.ID).Body.String(), attr)
	lacksAll(t, "a guest's page", e.loginGuest(t, "guest@out.test").get("/a/"+open.ID).Body.String(), "data-decisions")
	lacksAll(t, "a page with its own script", an.get("/a/"+custom.ID).Body.String(), "data-decisions")
	if hidden, none := binh.get("/decisions/find?link="+secret.ID+"%23s1").Body.String(), binh.get("/decisions/find?link="+open.ID+"%23zz").Body.String(); hidden != none {
		t.Errorf("hidden %s, none %s", hidden, none)
	}
}
