package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"sync"
	"text/tabwriter"
	"time"
)

const probeEvery = 5 * time.Second

type series struct {
	mu   sync.Mutex
	took []time.Duration
	errs map[string]int
}

type recorder struct {
	epoch time.Time

	mu        sync.Mutex
	recording bool
	series    map[string]*series
}

func newRecorder() *recorder { return &recorder{epoch: time.Now(), series: map[string]*series{}} }

func (r *recorder) record(on bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.recording = on
}

func (r *recorder) of(op string, always bool) *series {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.recording && !always {
		return nil
	}
	s := r.series[op]
	if s == nil {
		s = &series{errs: map[string]int{}}
		r.series[op] = s
	}
	return s
}

func (s *series) put(d time.Duration) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.took = append(s.took, d)
}

func (r *recorder) add(op string, d time.Duration)    { r.of(op, false).put(d) }
func (r *recorder) always(op string, d time.Duration) { r.of(op, true).put(d) }

func (r *recorder) fail(op string, err error) {
	s := r.of(op, true)
	s.mu.Lock()
	defer s.mu.Unlock()
	kind := "network"
	var st *statusError
	if errors.As(err, &st) {
		kind = strconv.Itoa(st.code)
	}
	s.errs[kind]++
}

func (r *recorder) timed(ctx context.Context, op string, do func() error) error {
	return r.since(ctx, op, time.Now(), do)
}

func (r *recorder) since(ctx context.Context, op string, scheduled time.Time, do func() error) error {
	err := do()
	switch {
	case err == nil:
		r.add(op, time.Since(scheduled))
	case ctx.Err() == nil:
		r.fail(op, err)
	}
	return err
}

type line struct {
	Op     string         `json:"op"`
	Count  int            `json:"count"`
	PerSec float64        `json:"per_second"`
	P50    float64        `json:"p50_ms"`
	P95    float64        `json:"p95_ms"`
	P99    float64        `json:"p99_ms"`
	Max    float64        `json:"max_ms"`
	Errors map[string]int `json:"errors,omitempty"`
}

type serverUse struct {
	Procs      int     `json:"procs"`
	CPUCores   float64 `json:"cpu_cores"`
	HeapMB     float64 `json:"max_heap_mb"`
	PeakRSSMB  float64 `json:"peak_rss_mb"`
	Goroutines int     `json:"max_goroutines"`
	DBWaitSecs float64 `json:"db_wait_seconds"`
	DBWaits    int64   `json:"db_waits"`
}

type result struct {
	Scenario string     `json:"scenario"`
	Users    int        `json:"users"`
	Lines    []line     `json:"lines"`
	Server   *serverUse `json:"server,omitempty"`
}

func percentile(sorted []time.Duration, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	i := min(int(p*float64(len(sorted))), len(sorted)-1)
	return float64(sorted[i].Microseconds()) / 1000
}

func (r *recorder) result(scenario string, users int, length time.Duration) result {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := result{Scenario: scenario, Users: users}
	for _, name := range slices.Sorted(maps.Keys(r.series)) {
		s := r.series[name]
		s.mu.Lock()
		t := slices.Sorted(slices.Values(s.took))
		out.Lines = append(out.Lines, line{Op: name, Count: len(t), PerSec: float64(len(t)) / length.Seconds(),
			P50: percentile(t, .5), P95: percentile(t, .95), P99: percentile(t, .99), Max: percentile(t, 1), Errors: maps.Clone(s.errs)})
		s.mu.Unlock()
	}
	return out
}

func (res result) print(w io.Writer) {
	fmt.Fprintf(w, "\n%s, %d members\n", res.Scenario, res.Users)
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', tabwriter.AlignRight)
	fmt.Fprintln(t, "operation\tcount\tper s\tp50 ms\tp95 ms\tp99 ms\tmax ms\terrors\t")
	for _, l := range res.Lines {
		fmt.Fprintf(t, "%s\t%d\t%.1f\t%.1f\t%.1f\t%.1f\t%.1f\t%s\t\n", l.Op, l.Count, l.PerSec, l.P50, l.P95, l.P99, l.Max, errorText(l.Errors))
	}
	t.Flush()
	if u := res.Server; u != nil {
		fmt.Fprintf(w, "server: %.2f CPU cores of %d, heap %.0f MB, peak RSS %.0f MB, %d goroutines, %d waits for the database, %.1f s in all\n",
			u.CPUCores, u.Procs, u.HeapMB, u.PeakRSSMB, u.Goroutines, u.DBWaits, u.DBWaitSecs)
	}
}

func errorText(errs map[string]int) string {
	if len(errs) == 0 {
		return "0"
	}
	text := ""
	for _, k := range slices.Sorted(maps.Keys(errs)) {
		text += fmt.Sprintf("%d×%s ", errs[k], k)
	}
	return text
}

type serverStats struct {
	Goroutines int     `json:"goroutines"`
	HeapMB     float64 `json:"heap_mb"`
	PeakRSSMB  float64 `json:"peak_rss_mb"`
	CPUSeconds float64 `json:"cpu_seconds"`
	DBWaits    int64   `json:"db_waits"`
	DBWaitSecs float64 `json:"db_wait_seconds"`
	Procs      int     `json:"procs"`
}

func watchServer(ctx context.Context, s *site, debug string) (finish func() (*serverUse, error)) {
	if debug == "" {
		return func() (*serverUse, error) { return nil, nil }
	}
	read := func() (serverStats, error) {
		var st serverStats
		b, err := s.do(ctx, http.MethodGet, debug+"/debug/stats", nil, nil)
		if err != nil {
			return st, err
		}
		return st, json.Unmarshal(b, &st)
	}
	ctx, stop := context.WithCancel(ctx)
	start := time.Now()
	first, firstErr := read()
	var use serverUse
	note := func(st serverStats) {
		use.Goroutines, use.HeapMB = max(use.Goroutines, st.Goroutines), max(use.HeapMB, st.HeapMB)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for sleep(ctx, probeEvery) {
			if st, err := read(); err == nil {
				note(st)
			}
		}
	}()
	return func() (*serverUse, error) {
		last, err := read()
		stop()
		<-done
		if err := errors.Join(firstErr, err); err != nil {
			return nil, err
		}
		note(last)
		use.Procs, use.PeakRSSMB = last.Procs, last.PeakRSSMB
		use.CPUCores = (last.CPUSeconds - first.CPUSeconds) / time.Since(start).Seconds()
		use.DBWaits, use.DBWaitSecs = last.DBWaits-first.DBWaits, last.DBWaitSecs-first.DBWaitSecs
		return &use, nil
	}
}
