package thumbs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// LiveEvery is the shortest gap between two renders of one live page; edits never postpone a due render.
const LiveEvery = 5 * time.Minute

// Path returns where the thumbnail of pageID at version lives, or "" if the ID or version is unsafe.
func Path(dataDir, pageID string, version int) string {
	if pageID == "" || pageID == "." || strings.ContainsAny(pageID, `/\`) || strings.Contains(pageID, "..") || version < 1 {
		return ""
	}
	return filepath.Join(dataDir, "pages", pageID, "thumbs", strconv.Itoa(version)+".jpg")
}

// LivePath returns where the current thumbnail of a live page lives, or "" if the ID is unsafe.
func LivePath(dataDir, pageID string) string {
	p := Path(dataDir, pageID, 1)
	if p == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(p), "live.jpg")
}

// job renders pageID at version; version 0 is the live page's current state.
type job struct {
	id      string
	version int
}

type pendingJob struct {
	version int
	ownerID int64
}

// Service renders thumbnails one at a time and stores them next to the page files.
type Service struct {
	dataDir  string
	r        Renderer
	frameURL func(ctx context.Context, pageID string, version int, ownerID int64) string
	wake     chan struct{}
	// liveFrame and liveEvery are set by SetLive before Run.
	liveFrame  func(ctx context.Context, pageID string) string
	liveEvery  time.Duration
	now        func() time.Time
	chromeSlot chan struct{}

	mu       sync.Mutex
	pending  map[string]pendingJob
	liveDue  map[string]time.Time
	running  *job
	failed   map[job]bool
	onResult func(error)
}

// NewService returns a service; a nil renderer disables rendering but Has still reads the disk.
// frameURL returns "" when the version should not be rendered now; that job is dropped, not marked failed.
func NewService(dataDir string, r Renderer, frameURL func(ctx context.Context, pageID string, version int, ownerID int64) string) *Service {
	return &Service{
		dataDir:    dataDir,
		r:          r,
		frameURL:   frameURL,
		wake:       make(chan struct{}, 1),
		chromeSlot: make(chan struct{}, 1),
		now:        time.Now,
		pending:    map[string]pendingJob{},
		liveDue:    map[string]time.Time{},
		failed:     map[job]bool{},
	}
}

// SetLive enables live thumbnails at most once per every; frame returns "" when the page should not be rendered now. Call it before Run.
func (s *Service) SetLive(frame func(ctx context.Context, pageID string) string, every time.Duration) {
	s.liveFrame, s.liveEvery = frame, every
}

// OnResult gets every Chrome render's outcome, nil on success; skipped jobs are not reported.
func (s *Service) OnResult(f func(error)) {
	s.mu.Lock()
	s.onResult = f
	s.mu.Unlock()
}

func (s *Service) result(ctx context.Context, err error) {
	s.mu.Lock()
	f := s.onResult
	s.mu.Unlock()
	if f != nil && ctx.Err() == nil {
		f(err)
	}
}

// HasLive reports whether a live page has a thumbnail.
func (s *Service) HasLive(pageID string) bool { return s.Rev(pageID, 0, true) != 0 }

// Rev is the thumbnail file's mtime in Unix seconds, or 0 when there is none.
func (s *Service) Rev(pageID string, version int, live bool) int64 {
	p := Path(s.dataDir, pageID, version)
	if live {
		p = LivePath(s.dataDir, pageID)
	}
	if p == "" {
		return 0
	}
	fi, err := os.Stat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return 0
	}
	return fi.ModTime().Unix()
}

// EnqueueLive schedules a live page render LiveEvery from now unless one is due; it only touches memory, so it is safe under a writer's lock.
func (s *Service) EnqueueLive(pageID string) { s.addLive(pageID, s.liveEvery) }

// EnqueueLiveNow renders a live page at the worker's next turn; a new version is not an edit burst, so it skips the throttle.
func (s *Service) EnqueueLiveNow(pageID string) { s.addLive(pageID, 0) }

// DropLive removes a page's live thumbnail, for a page that is no longer live.
func (s *Service) DropLive(pageID string) error {
	p := LivePath(s.dataDir, pageID)
	if p == "" {
		return nil
	}
	if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove live thumb: %w", err)
	}
	return nil
}

// RemoveStaleTemp deletes temp files a crash left between write and rename; call it before Run.
func (s *Service) RemoveStaleTemp() {
	tmps, err := filepath.Glob(filepath.Join(s.dataDir, "pages", "*", "thumbs", "*.tmp"))
	if err != nil {
		log.Printf("thumbs: list temp files: %v", err)
		return
	}
	for _, t := range tmps {
		if err := os.Remove(t); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Printf("thumbs: remove temp file: %v", err)
		}
	}
}

// BackfillLive renders a live page now if it has no thumbnail yet.
func (s *Service) BackfillLive(pageID string) {
	if !s.HasLive(pageID) {
		s.addLive(pageID, 0)
	}
}

func (s *Service) addLive(pageID string, delay time.Duration) {
	if s.r == nil || s.liveFrame == nil || LivePath(s.dataDir, pageID) == "" {
		return
	}
	at := s.now().Add(delay)
	s.mu.Lock()
	cur, ok := s.liveDue[pageID]
	changed := !ok || at.Before(cur)
	if changed {
		s.liveDue[pageID] = at
	}
	s.mu.Unlock()
	// A kept due time is already on the worker's timer.
	if !changed {
		return
	}
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Has reports whether the thumbnail file for pageID at version exists.
func (s *Service) Has(pageID string, version int) bool {
	p := Path(s.dataDir, pageID, version)
	if p == "" {
		return false
	}
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}

// Enqueue asks for a thumbnail of pageID at version; a newer queued version replaces an older one.
func (s *Service) Enqueue(pageID string, version int, ownerID int64) {
	if s.r == nil || Path(s.dataDir, pageID, version) == "" || s.Has(pageID, version) {
		return
	}
	j := job{id: pageID, version: version}
	s.mu.Lock()
	if s.failed[j] || (s.running != nil && *s.running == j) {
		s.mu.Unlock()
		return
	}
	if cur, ok := s.pending[pageID]; ok && cur.version >= version {
		s.mu.Unlock()
		return
	}
	s.pending[pageID] = pendingJob{version: version, ownerID: ownerID}
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run is the only worker; it returns when ctx is done.
func (s *Service) Run(ctx context.Context) {
	for {
		// One timer for the earliest live job, not one per page.
		var timer *time.Timer
		var fire <-chan time.Time
		if at, ok := s.nextLiveDue(); ok {
			timer = time.NewTimer(at.Sub(s.now()))
			fire = timer.C
		}
		select {
		case <-ctx.Done():
		case <-s.wake:
		case <-fire:
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
		for ctx.Err() == nil {
			j, owner, ok := s.next()
			if !ok {
				break
			}
			err := s.render(ctx, j, owner)
			s.mu.Lock()
			s.running = nil
			// A shutdown is not the page's fault, so it stays retryable after restart; a live page retries on its next edit.
			if err != nil && ctx.Err() == nil && j.version != 0 {
				s.failed[j] = true
			}
			s.mu.Unlock()
			if err != nil && ctx.Err() == nil {
				log.Printf("thumbs: render %s@%d: %v", j.id, j.version, err)
			}
		}
	}
}

func (s *Service) next() (job, int64, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, p := range s.pending {
		delete(s.pending, id)
		j := job{id: id, version: p.version}
		s.running = &j
		return j, p.ownerID, true
	}
	now := s.now()
	for id, at := range s.liveDue {
		if !at.After(now) {
			delete(s.liveDue, id)
			j := job{id: id}
			s.running = &j
			return j, 0, true
		}
	}
	return job{}, 0, false
}

func (s *Service) nextLiveDue() (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var next time.Time
	for _, at := range s.liveDue {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return next, !next.IsZero()
}

func (s *Service) takeSlot(ctx context.Context) (release func(), err error) {
	select {
	case s.chromeSlot <- struct{}{}:
		return func() { <-s.chromeSlot }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// ReadsPDF reports whether Chrome is there to read PDFs.
func (s *Service) ReadsPDF() bool {
	_, ok := s.r.(PDFReader)
	return ok
}

// ReadPDF reads one PDF in the slot previews use, so a preview waits for at most one file.
func (s *Service) ReadPDF(ctx context.Context, open func() (io.ReadCloser, error)) ([]string, error) {
	r, ok := s.r.(PDFReader)
	if !ok {
		return nil, ErrNoPDFReader
	}
	release, err := s.takeSlot(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	return r.ReadPDF(ctx, open)
}

func (s *Service) render(ctx context.Context, j job, ownerID int64) error {
	release, err := s.takeSlot(ctx)
	if err != nil {
		return err
	}
	defer release()
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	frame := func() string { return s.frameURL(rctx, j.id, j.version, ownerID) }
	if j.version == 0 {
		frame = func() string { return s.liveFrame(rctx, j.id) }
	}
	u := frame()
	if u == "" {
		// Rendering now would capture an error page; the job may become valid again later.
		return nil
	}
	if pf, ok := s.r.(Preflighter); ok {
		if err := pf.Preflight(rctx, u); errors.Is(err, errUnavailable) {
			log.Printf("thumbs: skip %s@%d: %v", j.id, j.version, err)
			return nil
		} else if err != nil {
			s.result(ctx, err)
			return err
		}
	}
	jpg, err := s.r.Render(rctx, u)
	s.result(ctx, err)
	if err != nil {
		return err
	}
	// The page may have been trashed or the owner removed during the render.
	if frame() == "" {
		return nil
	}
	if j.version == 0 {
		return s.storeLive(j.id, jpg)
	}
	return s.store(j, jpg)
}

func (s *Service) storeLive(pageID string, jpg []byte) error {
	dst := LivePath(s.dataDir, pageID)
	if ok, err := thumbDir(filepath.Dir(dst)); !ok {
		return err
	}
	return writeAtomic(dst, jpg)
}

// thumbDir creates the thumbs folder; ok is false when the page folder was purged, which it never recreates.
func thumbDir(dir string) (ok bool, err error) {
	if err := os.Mkdir(dir, 0o755); errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil && !errors.Is(err, os.ErrExist) {
		return false, fmt.Errorf("thumbs dir: %w", err)
	}
	return true, nil
}

func writeAtomic(dst string, jpg []byte) error {
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, jpg, 0o644); err != nil {
		return errors.Join(fmt.Errorf("write thumb: %w", err), os.Remove(tmp))
	}
	if err := os.Rename(tmp, dst); err != nil {
		return errors.Join(fmt.Errorf("rename thumb: %w", err), os.Remove(tmp))
	}
	return nil
}

func (s *Service) store(j job, jpg []byte) error {
	dst := Path(s.dataDir, j.id, j.version)
	dir := filepath.Dir(dst)
	if ok, err := thumbDir(dir); !ok {
		return err
	}
	olds, err := filepath.Glob(filepath.Join(dir, "*.jpg"))
	if err != nil {
		return fmt.Errorf("list old thumbs: %w", err)
	}
	for _, old := range olds {
		// A late render of an older version must not replace a newer thumbnail.
		if n, err := strconv.Atoi(strings.TrimSuffix(filepath.Base(old), ".jpg")); err == nil && n > j.version {
			return nil
		}
	}
	if err := writeAtomic(dst, jpg); err != nil {
		return err
	}
	for _, old := range olds {
		if old != dst {
			if err := os.Remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove old thumb: %w", err)
			}
		}
	}
	return nil
}
