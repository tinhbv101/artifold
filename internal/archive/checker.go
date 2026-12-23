package archive

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const (
	checkFile   = ".check.json"
	staleGrace  = 2 * time.Hour
	causeStale  = "stale"
	alertBroken = "Bản sao lưu mới nhất không khôi phục được; xem trang Tình trạng"
	alertStale  = "Không có bản sao lưu mới theo lịch hằng ngày; xem trang Tình trạng"
)

type checkState struct {
	Last, Skipped *Check
	Alerted       []string
}

// CheckStatus is what administrators see; Last is the last check that finished, Skipped a later one that could not run.
type CheckStatus struct {
	Running       bool
	Last, Skipped *Check
	Stale         bool
}

// Causes lists what needs an administrator: the code of a broken backup, and "stale" when the newest one is late.
func (s CheckStatus) Causes() []string {
	var out []string
	if s.Last != nil && s.Last.Code != CheckOK {
		out = append(out, s.Last.Code)
	}
	if s.Stale {
		out = append(out, causeStale)
	}
	return out
}

// Checker is a Runner that also restores its newest backup on request, one at a time, and keeps the result beside the backups.
type Checker struct {
	Runner
	statfs  func(path string) (free, total uint64, err error)
	alert   func(kind, text string) bool
	started time.Time
	kick    chan struct{}

	mu      sync.Mutex
	running bool
	state   checkState
}

func NewChecker(r Runner, statfs func(path string) (free, total uint64, err error), alert func(kind, text string) bool) *Checker {
	c := &Checker{Runner: r, statfs: statfs, alert: alert, started: time.Now(), kick: make(chan struct{}, 1)}
	if r.Dir == "" {
		return c
	}
	b, err := os.ReadFile(filepath.Join(r.Dir, checkFile))
	if err == nil {
		err = json.Unmarshal(b, &c.state)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Printf("backup check: read the last result: %v", err)
		c.state = checkState{}
	}
	return c
}

// Request asks Work for a check of the newest backup; it never blocks.
func (c *Checker) Request() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.running = true
	select {
	case c.kick <- struct{}{}:
	default:
	}
}

// Work clears what a crash left behind, then runs the requested checks until ctx ends.
func (c *Checker) Work(ctx context.Context) {
	if c.Dir != "" {
		if err := os.RemoveAll(filepath.Join(c.Dir, checkDir)); err != nil {
			log.Printf("backup check: %v", err)
		}
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.kick:
			c.check(ctx)
		}
	}
}

func (c *Checker) check(ctx context.Context) {
	defer func() {
		c.mu.Lock()
		c.running = len(c.kick) > 0
		c.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	start := time.Now()
	res := Check{At: start, Code: CheckNoBackup}
	list, err := List(c.Dir)
	if err == nil && len(list) > 0 {
		b := list[len(list)-1]
		res.Backup, res.BackupAt, res.Bytes = b.Name, b.At, b.Bytes
		err = c.verify(ctx, b)
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		res.Code, res.Missing = checkCode(err)
	} else if err != nil {
		res.Code = CheckFailed
	}
	if errors.Is(err, context.Canceled) {
		return
	}
	if err != nil {
		log.Printf("backup check: %s: %v", res.Backup, err)
	}
	res.Took = time.Since(start)
	c.mu.Lock()
	if res.ran() {
		c.state.Last, c.state.Skipped = &res, nil
	} else {
		c.state.Skipped = &res
	}
	c.save()
	c.mu.Unlock()
	c.Watch(time.Now())
}

func (c *Checker) save() {
	b, err := json.Marshal(c.state)
	if err == nil {
		err = os.MkdirAll(c.Dir, 0o700)
	}
	file := filepath.Join(c.Dir, checkFile)
	if err == nil {
		err = os.WriteFile(file+".tmp", b, 0o600)
	}
	if err == nil {
		err = os.Rename(file+".tmp", file)
	}
	if err != nil {
		log.Printf("backup check: keep the result: %v", err)
	}
}

// Status reads the state for the web app; now decides whether the newest backup is late.
func (c *Checker) Status(now time.Time) CheckStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	return CheckStatus{Running: c.running, Last: c.state.Last, Skipped: c.state.Skipped, Stale: c.stale(now)}
}

// Watch sends one alert for each cause that was not there before.
func (c *Checker) Watch(now time.Time) {
	if c.Dir == "" {
		return
	}
	causes := c.Status(now).Causes()
	c.mu.Lock()
	before := c.state.Alerted
	if slices.Equal(before, causes) {
		c.mu.Unlock()
		return
	}
	c.state.Alerted = causes
	c.save()
	c.mu.Unlock()
	for _, cause := range causes {
		if slices.Contains(before, cause) {
			continue
		}
		text := alertBroken
		if cause == causeStale {
			text = alertStale
		}
		c.alert("backup_check_"+cause, text)
	}
}

func (c *Checker) stale(now time.Time) bool {
	if c.Dir == "" {
		return false
	}
	list, err := List(c.Dir)
	if err != nil {
		log.Printf("backup check: %v", err)
		return false
	}
	slot := lastSlot(now)
	if len(list) == 0 {
		return c.started.Before(slot)
	}
	return list[len(list)-1].At.Before(slot.Add(-minGap))
}

// lastSlot is the start of the last quiet hour whose backup should be finished by now; a clock change can leave a day without one.
func lastSlot(now time.Time) time.Time {
	y, m, d := now.Date()
	for ; ; d-- {
		slot := time.Date(y, m, d, QuietHour, 0, 0, 0, now.Location())
		if slot.Hour() == QuietHour && !now.Before(slot.Add(staleGrace)) {
			return slot
		}
	}
}
