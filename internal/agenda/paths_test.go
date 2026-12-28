package agenda

import (
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/pages"
	"teampages/internal/paths"
)

func TestAReadingPathIsOneEntryOfMyWork(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	page := func(title string) string {
		p, err := e.ps.Create(ctx, an, title, []pages.File{{Path: "index.html", Data: []byte("x")}})
		e.check(err)
		return p.ID
	}
	one, two, shut := page("Trang một"), page("Trang hai"), page("Trang kín")
	for _, id := range []string{one, two} {
		e.check(e.ps.SetShare(ctx, an, id, binh.Email, pages.RoleView))
	}
	p, err := e.reading.Create(ctx, an, paths.Input{Title: "Người mới", Steps: []paths.StepInput{{PageID: one}, {PageID: two}, {PageID: shut}}})
	e.check(err)
	_, err = e.reading.Assign(ctx, an, p.ID, paths.AssignInput{People: []int64{binh.ID}, Due: "2026-12-25", Confirm: true})
	e.check(err)
	for _, kind := range []string{"", KindPath} {
		l, err := e.Mine(ctx, binh, kind, ict)
		if err != nil || len(l.Entries) != 1 || l.Entries[0].Kind != KindPath || l.Entries[0].Title != "Người mới" || l.Entries[0].Day != "2026-12-25" ||
			l.Entries[0].Path != "/paths/"+p.ID || l.Entries[0].Group(l.Today) != GroupWeek || l.Entries[0].Reading == nil || l.Entries[0].Reading.Total != 2 || l.Entries[0].Detail != "0/2" || len(l.Pages) != 0 {
			t.Errorf("kind %q = %+v %v", kind, l, err)
		}
	}
	w, err := e.Work(ctx, binh, "", "", "https://app.example.test", true)
	e.check(err)
	b, err := json.Marshal(w)
	e.check(err)
	if len(w.Items) != 0 || len(w.Paths) != 1 || w.Paths[0].ID != p.ID || w.Paths[0].URL != "https://app.example.test/paths/"+p.ID || strings.Contains(string(b), "Trang") {
		t.Errorf("work = %s", b)
	}
	if l, err := e.Mine(ctx, binh, KindCard, ict); err != nil || len(l.Entries) != 0 {
		t.Errorf("cards only = %+v %v", l.Entries, err)
	}
	if w, err := e.Work(ctx, an, "", "", "", true); err != nil || w.Paths == nil || len(w.Paths) != 0 {
		t.Errorf("the author's = %+v %v", w, err)
	}
	for _, s := range p.Steps[:2] {
		_, err := e.reading.Tick(ctx, binh, p.ID, s.ID, true)
		e.check(err)
	}
	if l, err := e.Mine(ctx, binh, "", ict); err != nil || len(l.Entries) != 0 {
		t.Errorf("finished, but %+v %v", l.Entries, err)
	}
}

func TestMyWorkSaysWhenThereAreMoreReadingPaths(t *testing.T) {
	e := newEnv(t)
	an, binh := e.user("an@example.com"), e.user("binh@example.com")
	p, err := e.ps.Create(ctx, an, "Trang", []pages.File{{Path: "index.html", Data: []byte("x")}})
	e.check(err)
	e.check(e.ps.SetShare(ctx, an, p.ID, binh.Email, pages.RoleView))
	fill := func(prefix string, n int) {
		_, err := e.d.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?2) INSERT INTO paths(id, title, author_id, created_at) SELECT ?1 || i, 'x', ?3, 1 FROM n`, prefix, n, an.ID)
		e.check(err)
		_, err = e.d.Exec(`INSERT INTO path_steps(id, path_id, pos, page_id) SELECT 's' || id, id, 0, ? FROM paths WHERE id NOT IN (SELECT path_id FROM path_steps)`, p.ID)
		e.check(err)
		_, err = e.d.Exec(`INSERT INTO path_people(path_id, user_id) SELECT id, ? FROM paths WHERE id NOT IN (SELECT path_id FROM path_people)`, binh.ID)
		e.check(err)
	}
	for i, n := range []int{paths.MaxListed, 1} {
		fill(string(rune('a'+i)), n)
		if l, err := e.Mine(ctx, binh, KindPath, ict); err != nil || len(l.Entries) != paths.MaxListed || l.Partial != (i == 1) {
			t.Errorf("fill %d: %d entries, partial %v, %v", i, len(l.Entries), l.Partial, err)
		}
	}
}
