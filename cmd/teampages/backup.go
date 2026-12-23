package main

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"time"

	"teampages/internal/archive"
	"teampages/internal/config"
	"teampages/internal/monitor"
)

func newBackup(cfg config.Config, d *sql.DB, mon *monitor.Monitor) *archive.Checker {
	s := cfg.BackupS3
	r := archive.Runner{DB: d, DataDir: cfg.DataDir, Dir: cfg.BackupDir, Client: &http.Client{},
		S3: archive.S3Config{Endpoint: s.Endpoint, Bucket: s.Bucket, KeyID: s.KeyID, Secret: s.Secret, Region: s.Region}}
	list, err := archive.List(r.Dir)
	if err != nil {
		log.Printf("list backups: %v", err)
	}
	if len(list) > 0 {
		last := list[len(list)-1]
		mon.RecordBackup(last.At, last.Bytes, false, nil)
	}
	space := statfs
	if space == nil {
		space = monitor.Statfs
	}
	return archive.NewChecker(r, space, mon.Alert)
}

func backupIfDue(ctx context.Context, a app, now time.Time) {
	if a.backup.Dir == "" || !a.backup.Due(now) {
		return
	}
	b, err := a.backup.Run(ctx, now)
	if errors.Is(err, archive.ErrUpload) {
		err = errors.Join(monitor.ErrUpload, err)
	}
	a.mon.RecordBackup(now, b.Bytes, b.Uploaded, err)
	if b.Name != "" {
		a.backup.Request()
	}
}
