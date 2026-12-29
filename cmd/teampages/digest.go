package main

import (
	"database/sql"

	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/digest"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/monitor"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

// newDigest always returns a service so settings and unsubscribe links work; it sends only when SMTP is configured.
func newDigest(cfg config.Config, d *sql.DB, ps *pages.Service, users *auth.Store, notes *notify.Store, ls *live.Store, mon *monitor.Monitor) *digest.Service {
	o := digest.Options{DB: d, Pages: ps, Users: users, Notes: notes, From: cfg.SMTP.From, AppOrigin: cfg.AppOrigin,
		Key: cfg.SigningKey, Delay: digest.DefaultDelay, Snapshot: ls.Snapshot, DocTasks: doc.NewTaskIndex(d).DueBetween,
		OnResult: mon.Recorder(monitor.KindDigest), Alert: mon.Alert}
	if s := cfg.SMTP; s.Host != "" {
		o.Sender = &digest.SMTP{Host: s.Host, Port: s.Port, User: s.User, Pass: s.Pass, From: s.From}
	}
	return digest.New(o)
}
