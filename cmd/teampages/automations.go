package main

import (
	"database/sql"
	"encoding/json"
	"time"

	"teampages/internal/auth"
	"teampages/internal/automations"
	"teampages/internal/channels"
	"teampages/internal/config"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/webhooks"
)

func newAutomations(cfg config.Config, d *sql.DB, ps *pages.Service, ls *live.Server, users *auth.Store, nt *notify.Service,
	chans *channels.Service, hooks *webhooks.Service, bus *events.Bus) *automations.Service {
	s := automations.New(automations.Deps{DB: d, Pages: ps, Live: ls, Users: users, Notify: nt, Channels: chans, Webhooks: hooks,
		AppOrigin: cfg.AppOrigin, Now: time.Now})
	bus.Subscribe(s.Publish)
	return s
}

// liveComments hands new live comments to keyword rules; comments written by automations are skipped.
func liveComments(s *automations.Service, pageID string, a live.Author, created []live.Record) {
	if s == nil || a.Source != "" {
		return
	}
	for _, r := range created {
		var c struct {
			Text string `json:"text"`
		}
		if r.Coll == "comments" && !r.Deleted && json.Unmarshal(r.Data, &c) == nil && c.Text != "" {
			s.Comment(pageID, a.ID, c.Text)
		}
	}
}
