package main

import (
	"database/sql"
	"log"
	"net/url"
	"slices"
	"time"

	"teampages/internal/config"
	"teampages/internal/monitor"
	"teampages/internal/push"
	"teampages/internal/thumbs"
)

var statfs func(path string) (free, total uint64, err error)

func newMonitor(cfg config.Config, d *sql.DB, r thumbs.Renderer) *monitor.Monitor {
	chrome := monitor.ChromeOK
	switch {
	case cfg.Chrome == "":
		chrome = monitor.ChromeOff
	case r == nil:
		chrome = monitor.ChromeFailing
	}
	return monitor.New(monitor.Options{
		DB: d, DataDir: cfg.DataDir, Chrome: chrome, Version: monitor.BuildVersion(), Statfs: statfs,
		Alert: monitor.NewAlerter(cfg.AlertWebhook, hostOf(cfg.AppOrigin), time.Now),
	})
}

func hostOf(origin string) string {
	u, err := url.Parse(origin)
	if err != nil {
		return origin
	}
	return u.Host
}

func watchPush(mon *monitor.Monitor, cfg config.Config, enabled []string, pw *push.Worker) {
	for _, p := range cfg.PushProviders() {
		if !slices.Contains(enabled, p) {
			mon.Record(monitor.KindPush, monitor.ErrConfig)
			mon.Alert("push_config", "Thông báo đẩy "+p+" bị tắt: không nạp được khóa của nhà cung cấp")
		}
	}
	if pw == nil {
		return
	}
	pw.OnResult(func(err error) {
		if !push.IsConfigError(err) {
			mon.Record(monitor.KindPush, err)
			return
		}
		mon.Record(monitor.KindPush, monitor.ErrConfig)
		mon.Alert("push_config", "Thông báo đẩy bị nhà cung cấp từ chối vì sai cấu hình máy chủ")
	})
}

func markRun(dataDir string, mon *monitor.Monitor) (cleanExit func(), err error) {
	unclean, done, err := monitor.MarkRunning(dataDir)
	if err != nil {
		return nil, err
	}
	if unclean {
		log.Print("previous run did not exit cleanly")
		mon.Alert("restart", "Máy chủ vừa khởi động lại sau khi dừng bất thường")
	}
	return func() {
		if err := done(); err != nil {
			log.Printf("remove run marker: %v", err)
		}
	}, nil
}
