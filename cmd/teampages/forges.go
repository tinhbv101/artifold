package main

import (
	"database/sql"
	"time"

	"teampages/internal/config"
	"teampages/internal/forges"
	"teampages/internal/live"
	"teampages/internal/notion"
	"teampages/internal/pages"
)

func newForges(cfg config.Config, d *sql.DB, ps *pages.Service, ls *live.Server, store *live.Store, sealer *notion.Sealer) *forges.Service {
	fg := forges.New(forges.Deps{DB: d, Pages: ps, Live: ls, Snapshot: store.Snapshot, Sealer: sealer, Guard: outboundGuard(cfg),
		AppOrigin: cfg.AppOrigin, Now: time.Now})
	ls.OnForge(fg.ServeLive)
	return fg
}
