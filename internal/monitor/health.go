package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"time"
)

const (
	markerFile   = "running"
	healthBudget = 2 * time.Second
)

// MarkRunning creates the data dir's run marker; unclean is true when a previous run never removed it. Call done only on a clean exit.
func MarkRunning(dataDir string) (unclean bool, done func() error, err error) {
	path := filepath.Join(dataDir, markerFile)
	_, statErr := os.Stat(path)
	unclean = statErr == nil
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return false, nil, err
	}
	return unclean, func() error { return os.Remove(path) }, nil
}

// BuildVersion is the VCS revision the binary was built from, or "dev".
func BuildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	for _, s := range info.Settings {
		if s.Key == "vcs.revision" && len(s.Value) >= 12 {
			return s.Value[:12]
		}
	}
	return "dev"
}

// Statfs is the free and total space of path's filesystem.
func Statfs(path string) (free, total uint64, err error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, err
	}
	bsize := uint64(st.Bsize)
	return uint64(st.Bavail) * bsize, uint64(st.Blocks) * bsize, nil
}

func (m *Monitor) diskFree() (pct float64, free uint64, err error) {
	free, total, err := m.o.Statfs(m.o.DataDir)
	if err != nil || total == 0 {
		return 0, 0, errors.Join(err, errors.New("disk size unknown"))
	}
	return math.Round(float64(free)/float64(total)*1000) / 10, free, nil
}

// CheckDisk alerts when the data disk has less than 10% free; it reports the free percentage.
func (m *Monitor) CheckDisk() (float64, bool) {
	pct, _, err := m.diskFree()
	if err != nil {
		log.Printf("disk free: %v", err)
		return 0, false
	}
	low := pct < lowDiskPct
	if low {
		m.Alert("disk", fmt.Sprintf("Ổ dữ liệu chỉ còn %g%% trống", pct))
	}
	return pct, !low
}

func (m *Monitor) dbOK(ctx context.Context) bool {
	if m.o.DB == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, healthBudget)
	defer cancel()
	var one int
	return m.o.DB.QueryRowContext(ctx, "SELECT 1").Scan(&one) == nil
}

type health struct {
	OK          bool    `json:"ok"`
	DB          string  `json:"db"`
	DiskFreePct float64 `json:"disk_free_pct"`
	Chrome      string  `json:"chrome"`
	Version     string  `json:"version"`
}

// ServeHTTP answers /healthz: 200 when the DB answers, the disk has 10% free and Chrome is not failing, else 503.
func (m *Monitor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := health{DB: "ok", Version: m.o.Version}
	dbOK := m.dbOK(r.Context())
	if !dbOK {
		h.DB = "error"
	}
	pct, diskOK := m.CheckDisk()
	h.DiskFreePct = pct
	m.mu.Lock()
	h.Chrome = m.chrome()
	m.mu.Unlock()
	h.OK = dbOK && diskOK && h.Chrome != ChromeFailing
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if h.OK {
		w.WriteHeader(http.StatusOK)
	} else {
		w.WriteHeader(http.StatusServiceUnavailable)
	}
	if err := json.NewEncoder(w).Encode(h); err != nil {
		log.Printf("healthz: %v", err)
	}
}

// Report is everything the admin status page shows.
type Report struct {
	Snapshot
	DBBytes, DiskFreeBytes int64
	DiskFreePct            float64
	Pages, LivePages       int
	Users                  int
	Uptime                 time.Duration
	Version                string
	Storage                []UserStorage
	Backup                 *BackupStatus
}

func (m *Monitor) Report(ctx context.Context) (Report, error) {
	r := Report{Snapshot: m.Snapshot(), Uptime: m.o.Now().Sub(m.started), Version: m.o.Version}
	if pct, free, err := m.diskFree(); err == nil {
		r.DiskFreePct, r.DiskFreeBytes = pct, int64(free)
	}
	err := m.o.DB.QueryRowContext(ctx, `SELECT
		(SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()),
		(SELECT COUNT(*) FROM pages WHERE deleted_at IS NULL),
		(SELECT COUNT(*) FROM pages WHERE deleted_at IS NULL AND live_kind != ''),
		(SELECT COUNT(*) FROM users)`).Scan(&r.DBBytes, &r.Pages, &r.LivePages, &r.Users)
	if err != nil {
		return r, err
	}
	r.Backup = m.lastBackup()
	r.Storage, err = m.storage(ctx)
	return r, err
}
