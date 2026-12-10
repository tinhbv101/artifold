package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"teampages/internal/api"
	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/config"
	"teampages/internal/content"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/sheet"
	"teampages/internal/livedata"
	"teampages/internal/mcpserver"
	"teampages/internal/notion"
	"teampages/internal/pages"
	"teampages/internal/web"
)

const (
	readHeaderTimeout = 10 * time.Second
	// Read/write budgets fit a 31 MiB upload body at ~300 kbit/s; WriteTimeout also counts from the end of the headers.
	readTimeout      = 15 * time.Minute
	writeTimeout     = 16 * time.Minute
	idleTimeout      = 2 * time.Minute
	shutdownGrace    = 30 * time.Second
	maintenanceEvery = time.Hour
	// Long enough for any reconnecting client to have seen the delete.
	tombstoneRetention = 30 * 24 * time.Hour
)

type app struct {
	handler http.Handler
	pages   *pages.Service
	store   *auth.Store
	live    *live.Store
	hub     *live.Hub
	liveSrv *live.Server
}

// liveAccess gives the live routes page access and display names.
type liveAccess struct {
	*pages.Service
	users *auth.Store
}

func (a liveAccess) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	if u.Name == "" {
		return u.Email, err
	}
	return u.Name, err
}

func newApp(cfg config.Config, d *sql.DB) (app, error) {
	store := auth.NewStore(d, cfg.AdminEmail, cfg.SessionTTL, time.Now)
	google, err := auth.NewGoogle(cfg, store)
	if err != nil {
		return app{}, err
	}
	kinds := []live.Kind{live.Board, sheet.Kind, design.Kind}
	ps := pages.NewService(d, store, cfg.DataDir,
		pages.Limits{MaxFileBytes: cfg.MaxFileBytes, MaxVersionBytes: cfg.MaxVersionBytes, MaxFiles: cfg.MaxVersionFiles}, live.Markers(kinds), time.Now)
	keys := apikey.NewService(d, store, time.Now)
	sealer, err := notion.NewSealer(cfg.SigningKey)
	if err != nil {
		return app{}, err
	}
	data := livedata.NewService(d, ps, notion.New(), sealer, time.Now)
	liveStore, hub := live.NewStore(d, time.Now), live.NewHub()
	ps.OnAccessChange(hub.CloseAll)
	liveSrv := live.NewServer(liveStore, hub, liveAccess{ps, store}, cfg.SigningKey,
		kinds, time.Now)
	handler := web.NewServer(web.Deps{
		Cfg: cfg, Auth: store, Google: google, Keys: keys, Pages: ps,
		Content:    content.NewHandler(cfg.SigningKey, ps.FileOnDisk, data, liveSrv, time.Now),
		MCP:        mcpserver.New(keys, ps, data, liveSrv, store.UserByID, cfg.AppOrigin),
		API:        api.New(api.Deps{Cfg: cfg, Auth: store, Keys: keys, Pages: ps, Live: liveSrv}),
		Data:       data,
		Hub:        hub,
		Live:       liveSrv,
		LiveLabels: live.Labels(kinds),
	})
	return app{handler, ps, store, liveStore, hub, liveSrv}, nil
}

// maintain purges trash older than retention and expired sessions, and compacts sheets and designs; errors are only logged.
func maintain(ctx context.Context, a app, now time.Time, retention time.Duration) {
	if n, err := a.pages.PurgeTrash(ctx, now.Add(-retention)); err != nil {
		log.Printf("purge trash: %v", err)
	} else if n > 0 {
		log.Printf("purged %d trashed pages", n)
	}
	if _, err := a.store.PurgeExpiredSessions(ctx); err != nil {
		log.Printf("purge sessions: %v", err)
	}
	if _, err := a.live.PurgeTombstones(ctx, now.Add(-tombstoneRetention)); err != nil {
		log.Printf("purge tombstones: %v", err)
	}
	compacts := []struct {
		kind    string
		compact func(context.Context, *live.Server, string, time.Time) (int64, error)
	}{{sheet.Kind.Name, sheet.Compact}, {design.Kind.Name, design.Compact}}
	for _, c := range compacts {
		ids, err := a.pages.LivePageIDs(ctx, c.kind)
		if err != nil {
			log.Printf("list %s pages: %v", c.kind, err)
		}
		for _, id := range ids {
			if _, err := c.compact(ctx, a.liveSrv, id, now); err != nil {
				log.Printf("compact %s %s: %v", c.kind, id, err)
			}
		}
	}
}

func maintainLoop(ctx context.Context, a app, retention time.Duration) {
	t := time.NewTicker(maintenanceEvery)
	defer t.Stop()
	for {
		maintain(ctx, a, time.Now(), retention)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func main() {
	if err := run(); err != nil {
		log.Printf("fatal: %v", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load(os.Getenv)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return err
	}
	d, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	if err != nil {
		return err
	}
	defer d.Close()
	a, err := newApp(cfg, d)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go maintainLoop(ctx, a, cfg.TrashRetention)

	srv := &http.Server{Addr: cfg.ListenAddr, Handler: a.handler, ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout: readTimeout, WriteTimeout: writeTimeout, IdleTimeout: idleTimeout}
	srv.RegisterOnShutdown(a.hub.Shutdown)
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	log.Printf("listening on %s (app %s, content %s)", cfg.ListenAddr, cfg.AppOrigin, cfg.ContentOrigin)

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	// Long-lived MCP streams can outlast the grace period; cut them so a restart still exits cleanly.
	if err := srv.Shutdown(sctx); err != nil {
		log.Printf("shutdown: %v; closing open connections", err)
		srv.Close()
	}
	return nil
}
