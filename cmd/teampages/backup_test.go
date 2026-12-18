package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/archive"
	"teampages/internal/audit"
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
