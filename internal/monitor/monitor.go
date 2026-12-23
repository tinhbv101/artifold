// Package monitor keeps in-memory health counters, answers /healthz and sends optional webhook alerts.
package monitor

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	KindThumbs   = "thumbs"
	KindExport   = "export"
	KindPush     = "push"
	KindChannels = "channels"
	KindViews    = "views"
	KindDigest   = "digest"

	ChromeOK      = "ok"
	ChromeOff     = "off"
	ChromeFailing = "failing"

	maxServerErrors = 20
	failureWindow   = 10 * time.Minute
	failureAlertAt  = 5
	lowDiskPct      = 10
)

// Counter tallies one kind of background work; LastErr is a fixed label, never the raw error.
type Counter struct {
	OK, Failed int
	LastErrAt  time.Time
	LastErr    string
}

// ServerError is a 5xx answer; Where is the route pattern, never the raw path.
type ServerError struct {
	At     time.Time
	Where  string
	Status int
}

// Options configure a Monitor; Statfs defaults to the data dir's filesystem.
type Options struct {
	DB      *sql.DB
	DataDir string
	Now     func() time.Time
	Alert   *Alerter
	Chrome  string
	Version string
	Statfs  func(path string) (free, total uint64, err error)
}

type Monitor struct {
	o       Options
	started time.Time

	mu         sync.Mutex
	counters   map[string]*Counter
	renderFail []time.Time
	lastRender struct{ ok, fail time.Time }
	errs       []ServerError
	bk         backupState
}

func New(o Options) *Monitor {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Statfs == nil {
		o.Statfs = Statfs
	}
	if o.Chrome == "" {
		o.Chrome = ChromeOff
	}
	return &Monitor{o: o, started: o.Now(), counters: map[string]*Counter{
		KindThumbs: {}, KindExport: {}, KindPush: {}, KindChannels: {}, KindViews: {}, KindDigest: {},
	}}
}

// Alert forwards to the configured Alerter, if any.
func (m *Monitor) Alert(kind, text string) bool { return m.o.Alert.Alert(kind, text) }

// Record counts one attempt; err nil is a success. Five render or export failures within ten minutes raise an alert.
func (m *Monitor) Record(kind string, err error) {
	m.mu.Lock()
	now := m.o.Now()
	c := m.counters[kind]
	if c == nil {
		c = &Counter{}
		m.counters[kind] = c
	}
	render := kind == KindThumbs || kind == KindExport
	if err == nil {
		c.OK++
		if render {
			m.lastRender.ok = now
		}
		m.mu.Unlock()
		return
	}
	c.Failed++
	c.LastErrAt, c.LastErr = now, label(err)
	n := 0
	if render {
		m.lastRender.fail = now
		m.renderFail = append(recent(m.renderFail, now), now)
		n = len(m.renderFail)
	}
	m.mu.Unlock()
	if n >= failureAlertAt {
		m.Alert("render", fmt.Sprintf("%d lần chụp ảnh/xuất file thất bại trong 10 phút; kiểm tra Chrome", n))
	}
}

// ErrConfig marks a failure caused by the server's own settings, such as a push provider key.
var ErrConfig = errors.New("lỗi cấu hình")

// ErrDropped marks work skipped because its in-memory queue was full.
var ErrDropped = errors.New("bỏ qua vì hàng đợi đầy")

func label(err error) string {
	if errors.Is(err, ErrConfig) {
		return ErrConfig.Error()
	}
	if errors.Is(err, ErrDropped) {
		return ErrDropped.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "quá thời gian"
	}
	return "thất bại"
}

func recent(ts []time.Time, now time.Time) []time.Time {
	i := 0
	for i < len(ts) && now.Sub(ts[i]) >= failureWindow {
		i++
	}
	return ts[i:]
}

// ServerError remembers a 5xx answer; only the last few are kept.
func (m *Monitor) ServerError(where string, status int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.errs = append(m.errs, ServerError{At: m.o.Now(), Where: where, Status: status})
	if len(m.errs) > maxServerErrors {
		m.errs = m.errs[len(m.errs)-maxServerErrors:]
	}
}

// Snapshot is the in-memory part of the status page.
type Snapshot struct {
	Chrome   string
	Counters map[string]Counter
	Errors   []ServerError
}

func (m *Monitor) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Snapshot{Chrome: m.chrome(), Counters: map[string]Counter{}}
	for k, c := range m.counters {
		s.Counters[k] = *c
	}
	for i := len(m.errs) - 1; i >= 0; i-- {
		s.Errors = append(s.Errors, m.errs[i])
	}
	return s
}

func (m *Monitor) chrome() string {
	if m.o.Chrome != ChromeOK {
		return m.o.Chrome
	}
	failing := len(recent(m.renderFail, m.o.Now())) >= failureAlertAt && m.lastRender.fail.After(m.lastRender.ok)
	if failing {
		return ChromeFailing
	}
	return ChromeOK
}

// Recorder returns a Record bound to kind, for the workers' OnResult hooks.
func (m *Monitor) Recorder(kind string) func(error) {
	return func(err error) { m.Record(kind, err) }
}
