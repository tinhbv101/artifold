package thumbs

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Path returns where the thumbnail of pageID at version lives, or "" if the ID or version is unsafe.
func Path(dataDir, pageID string, version int) string {
	if pageID == "" || pageID == "." || strings.ContainsAny(pageID, `/\`) || strings.Contains(pageID, "..") || version < 1 {
		return ""
	}
	return filepath.Join(dataDir, "pages", pageID, "thumbs", strconv.Itoa(version)+".jpg")
}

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

	mu      sync.Mutex
	pending map[string]pendingJob
	running *job
	failed  map[job]bool
}

// NewService returns a service; a nil renderer disables rendering but Has still reads the disk.
// frameURL returns "" when the version should not be rendered now; that job is dropped, not marked failed.
func NewService(dataDir string, r Renderer, frameURL func(ctx context.Context, pageID string, version int, ownerID int64) string) *Service {
	return &Service{
		dataDir:  dataDir,
		r:        r,
		frameURL: frameURL,
		wake:     make(chan struct{}, 1),
		pending:  map[string]pendingJob{},
		failed:   map[job]bool{},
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
		select {
		case <-ctx.Done():
			return
		case <-s.wake:
		}
		for ctx.Err() == nil {
			j, owner, ok := s.next()
			if !ok {
				break
			}
			err := s.render(ctx, j, owner)
			s.mu.Lock()
			s.running = nil
			// A shutdown is not the page's fault, so it stays retryable after restart.
			if err != nil && ctx.Err() == nil {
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
	return job{}, 0, false
}

func (s *Service) render(ctx context.Context, j job, ownerID int64) error {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	u := s.frameURL(rctx, j.id, j.version, ownerID)
	if u == "" {
		// Rendering now would capture an error page; the job may become valid again later.
		return nil
	}
	if pf, ok := s.r.(Preflighter); ok {
		if err := pf.Preflight(rctx, u); errors.Is(err, errUnavailable) {
			log.Printf("thumbs: skip %s@%d: %v", j.id, j.version, err)
			return nil
		} else if err != nil {
			return err
		}
	}
	jpg, err := s.r.Render(rctx, u)
	if err != nil {
		return err
	}
	// The page may have been trashed or the owner removed during the render.
	if s.frameURL(rctx, j.id, j.version, ownerID) == "" {
		return nil
	}
	return s.store(j, jpg)
}

func (s *Service) store(j job, jpg []byte) error {
	dst := Path(s.dataDir, j.id, j.version)
	dir := filepath.Dir(dst)
	// Plain Mkdir fails if the page folder was purged meanwhile, so it is never recreated.
	if err := os.Mkdir(dir, 0o755); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("thumbs dir: %w", err)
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
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, jpg, 0o644); err != nil {
		return errors.Join(fmt.Errorf("write thumb: %w", err), os.Remove(tmp))
	}
	if err := os.Rename(tmp, dst); err != nil {
		return errors.Join(fmt.Errorf("rename thumb: %w", err), os.Remove(tmp))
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
