package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teampages/internal/archive"
	"teampages/internal/audit"
	"teampages/internal/live/sheet"
	"teampages/internal/templates"
)

func TestMaintainBacksUpDailyAndPurgesAudit(t *testing.T) {
	a, cfg := newTestApp(t)
	ctx := context.Background()
	owner := signIn(t, a.handler, a.store, cfg.SigningKey, "owner@example.com")
	if w := owner.upload("Report", "index.html", "<h1>hi</h1>"); w.Code >= 400 {
		t.Fatalf("upload: %d", w.Code)
	}
	created, err := a.audit.List(ctx, audit.Filter{Action: audit.ActionCreate})
	if err != nil || len(created) != 1 || created[0].ActorEmail != "owner@example.com" {
		t.Fatalf("create audit = %+v %v", created, err)
	}

	a.backup.Dir = filepath.Join(cfg.DataDir, "backups")
	y, m, d := time.Now().AddDate(1, 0, 2).Date()
	quiet := time.Date(y, m, d, archive.QuietHour, 30, 0, 0, time.Local)
	maintain(ctx, a, quiet.Add(-time.Hour), cfg.TrashRetention)
	if list, _ := archive.List(a.backup.Dir); len(list) != 0 {
		t.Fatalf("backup outside the quiet hour: %v", list)
	}
	maintain(ctx, a, quiet, cfg.TrashRetention)
	list, err := archive.List(a.backup.Dir)
	if err != nil || len(list) != 1 {
		t.Fatalf("backups = %v %v", list, err)
	}
	rep, err := a.mon.Report(ctx)
	if err != nil || rep.Backup == nil || rep.Backup.Failed || rep.Backup.Bytes != list[0].Bytes {
		t.Fatalf("status = %+v %v", rep.Backup, err)
	}
	if old, _ := a.audit.List(ctx, audit.Filter{}); len(old) != 0 {
		t.Fatalf("old audit kept: %+v", old)
	}
}

func TestBackupOfRealPagesPassesItsCheck(t *testing.T) {
	statfs = func(string) (uint64, uint64, error) { return 1 << 40, 1 << 41, nil }
	t.Cleanup(func() { statfs = nil })
	a, cfg := newTestApp(t)
	owner := signIn(t, a.handler, a.store, cfg.SigningKey, "owner@example.com")
	if w := owner.upload("Report", "index.html", "<h1>hi</h1>"); w.Code >= 400 {
		t.Fatalf("upload: %d", w.Code)
	}
	u, err := a.store.UserByEmail(context.Background(), "owner@example.com")
	if err != nil {
		t.Fatal(err)
	}
	p, err := a.pages.Create(context.Background(), u, "Bảng", templates.Shell(sheet.Kind.Name, "Bảng", nil))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.pages.AddAttachment(context.Background(), u, p.ID, "a.txt", strings.NewReader("ghi chú")); err != nil {
		t.Fatal(err)
	}

	a.backup.Dir = filepath.Join(cfg.DataDir, "backups")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { a.backup.Work(ctx); close(done) }()
	defer func() { cancel(); <-done }()
	y, m, d := time.Now().Date()
	backupIfDue(ctx, a, time.Date(y, m, d, archive.QuietHour, 30, 0, 0, time.Local))
	for end := time.Now().Add(20 * time.Second); a.backup.Status(time.Now()).Running; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out")
		}
	}
	s := a.backup.Status(time.Now())
	if s.Last == nil || s.Last.Code != archive.CheckOK || len(s.Causes()) != 0 {
		t.Fatalf("last = %+v skipped = %+v", s.Last, s.Skipped)
	}
}
