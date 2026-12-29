package digest

import (
	"context"
	"slices"
	"strings"
	"testing"

	"teampages/internal/live/doc"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestAnAssignmentLinksToItsCardOrDocumentTask(t *testing.T) {
	for ref, want := range map[string]string{"kc1": "#card=c1", "bb1": "#block=b1", "b": "", "x1": "", "": ""} {
		if _, got := noteLine(notify.Item{Note: notify.Note{Kind: notify.KindAssign, Ref: ref}, PageTitle: "Biên bản"}, "vi"); got != want {
			t.Errorf("ref %q links to %q, want %q", ref, got, want)
		}
	}
}

func TestTheDigestListsDocumentTasks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner, an := e.user(t, "chu@example.test", "Chủ"), e.user(t, "an@example.test", "An")
	page := func(title string) string {
		p, err := e.ps.Create(ctx, owner, title, []pages.File{{Path: "index.html", Data: []byte("x")}})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	open, secret := page("Biên bản"), page("Kín")
	if err := e.ps.SetShare(ctx, owner, open, an.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	var asked []string
	e.svc.o.DocTasks = func(_ context.Context, from, to string) ([]doc.DueTask, error) {
		asked = []string{from, to}
		return []doc.DueTask{{Page: open, Block: "b1", Text: "Gọi khách", Who: an.ID, Due: "2026-12-20"}, {Page: open, Block: "b2", Text: "Nộp phiếu", Who: an.ID, Due: "2026-12-10"},
			{Page: open, Block: "b3", Text: "Việc của chủ", Who: owner.ID, Due: "2026-12-20"}, {Page: secret, Block: "b4", Text: "Chuyện kín", Who: an.ID, Due: "2026-12-20"}}, nil
	}
	e.setFreq(t, an.ID, Daily, at(18, 7, 0))
	e.run(at(18, 8, 0))
	if len(e.sender.sent) != 1 || !slices.Equal(asked, []string{"2026-11-18", "2026-12-25"}) {
		t.Fatalf("sent %d, asked %v", len(e.sender.sent), asked)
	}
	_, text := textPart(t, e.sender.sent[0].msg)
	for _, w := range []string{"“Gọi khách” (hạn 20/12) trong “Biên bản”", open + "#block=b1", "“Nộp phiếu” (hạn 10/12)"} {
		if !strings.Contains(text, w) {
			t.Errorf("text lacks %q:\n%s", w, text)
		}
	}
	if late, soon := strings.Index(text, "Việc đã quá hạn"), strings.Index(text, "Việc đến hạn trong"); late < 0 || soon < late || strings.Contains(text, "Việc của chủ") || strings.Contains(text, "Chuyện kín") {
		t.Errorf("sections:\n%s", text)
	}
}
