package paths

import (
	"encoding/json"
	"strings"
	"testing"

	"teampages/internal/pages"
)

func TestJSONNeverTellsWhatAStepHides(t *testing.T) {
	e := newEnv(t)
	shut, open := e.page(e.an, "Tên kín"), e.page(e.an, "Mở", e.binh)
	p, err := e.CreateFrom(ctx, e.an, Body{Title: words("Người mới"), Steps: []StepInput{{PageID: shut, Note: words("ghi chú kín")}, {PageID: open}}})
	e.check(err)
	got, err := e.AssignFrom(ctx, e.an, p.ID, AssignBody{People: []string{e.binh.Email}, Due: "2026-12-31", Confirm: true})
	if err != nil || !got.Done {
		t.Fatalf("assigned = %+v %v", got, err)
	}
	text := func(v any) string {
		b, err := json.Marshal(v)
		e.check(err)
		return string(b)
	}
	mine := text(e.get(e.binh, p.ID).JSON("https://app.example.test"))
	for _, bad := range []string{shut, "Tên kín", "ghi chú kín", "binh@", `"people"`} {
		if strings.Contains(mine, bad) {
			t.Errorf("%q is told in %s", bad, mine)
		}
	}
	for _, good := range []string{open, `"title":"Mở"`, `"locked":1`, `"total":1`, `"open":false`, "https://app.example.test/paths/" + p.ID, `"due":"2026-12-31"`, "https://app.example.test/a/" + open} {
		if !strings.Contains(mine, good) {
			t.Errorf("%q is missing in %s", good, mine)
		}
	}
	author := text(e.get(e.an, p.ID).JSON(""))
	for _, good := range []string{`"email":"binh@example.com"`, `"blocked":["Tên kín"]`, `"left":["Mở"]`} {
		if !strings.Contains(author, good) {
			t.Errorf("%q is missing in %s", good, author)
		}
	}
	list, err := e.Listing(ctx, e.chi, "")
	e.check(err)
	if out := text(list); strings.Contains(out, "Mở") || strings.Contains(out, "an@") || !strings.Contains(out, `"step_count":2`) {
		t.Errorf("list = %s", out)
	}
	old := p.Version - 1
	_, err = e.UpdateFrom(ctx, e.an, p.ID, Body{Title: words("x"), Version: &old})
	e.refused(err, pages.ErrInvalid)
	_, err = e.UpdateFrom(ctx, e.an, p.ID, Body{WorkspaceID: 3})
	e.refused(err, pages.ErrInvalid)
	e.check(e.RemoveFrom(ctx, e.an, p.ID, "binh@example.com"))
	e.check(e.LeadsFrom(ctx, e.an, p.ID, []string{"chi@example.com"}))
	if got := e.get(e.an, p.ID); len(got.People) != 0 || len(got.Leads) != 1 {
		t.Errorf("after = %+v", got)
	}
}
