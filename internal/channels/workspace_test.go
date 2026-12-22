package channels

import (
	"context"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

func TestWorkspacePagesGoOnlyToWorkspaceChannels(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	admin, err := auth.NewStore(f.d, "admin@example.com", time.Hour, time.Now).UpsertUser(ctx, "admin@example.com", "Admin", "")
	if err != nil {
		t.Fatal(err)
	}
	w, err := f.ps.CreateWorkspace(ctx, admin, "Dự án")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ps.AddWorkspaceMember(ctx, admin, w.ID, f.alice.ID, 0); err != nil {
		t.Fatal(err)
	}
	wsPage, err := f.ps.Create(ctx, f.alice, "Trang không gian", []pages.File{{Path: "index.html", Data: []byte("<p>x</p>")}})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.ps.SetTeamAccess(ctx, f.alice, wsPage.ID, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if err := f.ps.MoveToWorkspace(ctx, f.alice, wsPage.ID, w.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Add(ctx, Input{Kind: KindSlack, Name: "Cả nhóm", WebhookURL: slackURL}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Add(ctx, Input{Kind: KindTelegram, Name: "Dự án", BotToken: botToken, ChatID: "-100123456", WorkspaceID: w.ID}); err != nil {
		t.Fatal(err)
	}
	list, err := f.svc.List(ctx)
	if err != nil || len(list) != 2 || list[1].WorkspaceID != w.ID {
		t.Fatalf("List = %+v, %v", list, err)
	}
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, "comment", f.teamPage.ID, "c1", f.bob.ID)})
	f.svc.Enqueue([]notify.Note{note(f.alice.ID, "comment", wsPage.ID, "c2", f.bob.ID)})
	f.svc.flush(ctx)
	sh, tg := f.slack.got(), f.tg.got()
	if len(sh) != 1 || len(tg) != 1 {
		t.Fatalf("hits slack=%d telegram=%d", len(sh), len(tg))
	}
	if text := sh[0].body["text"].(string); strings.Contains(text, "Trang không gian") || !strings.Contains(text, "Kế hoạch") {
		t.Errorf("team channel text = %q", text)
	}
	if text := tg[0].body["text"].(string); !strings.Contains(text, "Trang không gian") || strings.Contains(text, "Kế hoạch") {
		t.Errorf("workspace channel text = %q", text)
	}
	if err := f.svc.Add(ctx, Input{Kind: KindSlack, Name: "Sai", WebhookURL: slackURL, WorkspaceID: 999}); err == nil {
		t.Error("channel accepted an unknown workspace")
	}
}
