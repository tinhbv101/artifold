package main

import (
	"database/sql"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"net/http/pprof"
	"runtime"
	"syscall"
	"time"
)

const (
	blockSampleNS       = int(10 * time.Millisecond)
	mutexSampleFraction = 100
)

type debugStats struct {
	Goroutines int     `json:"goroutines"`
	HeapMB     float64 `json:"heap_mb"`
	PeakRSSMB  float64 `json:"peak_rss_mb"`
	CPUSeconds float64 `json:"cpu_seconds"`
	DBWaits    int64   `json:"db_waits"`
	DBWaitSecs float64 `json:"db_wait_seconds"`
	Procs      int     `json:"procs"`
}

func readDebugStats(d *sql.DB) (debugStats, error) {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return debugStats{}, err
	}
	rssUnit := 1024.0
	if runtime.GOOS == "darwin" {
		rssUnit = 1
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	pool := d.Stats()
	return debugStats{Goroutines: runtime.NumGoroutine(), HeapMB: float64(m.HeapAlloc) / (1 << 20), PeakRSSMB: float64(ru.Maxrss) * rssUnit / (1 << 20),
		CPUSeconds: time.Duration(ru.Utime.Nano() + ru.Stime.Nano()).Seconds(), DBWaits: pool.WaitCount, DBWaitSecs: pool.WaitDuration.Seconds(),
		Procs: runtime.GOMAXPROCS(0)}, nil
}

func debugMux(d *sql.DB) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /debug/pprof/", pprof.Index)
	mux.HandleFunc("GET /debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("GET /debug/pprof/trace", pprof.Trace)
	mux.HandleFunc("GET /debug/stats", func(w http.ResponseWriter, _ *http.Request) {
		st, err := readDebugStats(d)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(st); err != nil {
			log.Printf("debug stats: %v", err)
		}
	})
	return mux
}

func startDebug(addr string, d *sql.DB) (closeDebug func(), err error) {
	if addr == "" {
		return func() {}, nil
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, err
	}
	runtime.SetBlockProfileRate(blockSampleNS)
	runtime.SetMutexProfileFraction(mutexSampleFraction)
	srv := &http.Server{Handler: debugMux(d), ReadHeaderTimeout: readHeaderTimeout}
	go srv.Serve(ln)
	log.Printf("debug listener on %s", ln.Addr())
	return func() {
		if err := srv.Close(); err != nil {
			log.Printf("close debug listener: %v", err)
		}
	}, nil
}
