// Package export renders a page to PDF or PNG bytes on demand with the server's sandboxed Chrome.
package export

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"slices"
	"sync"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

const (
	timeout     = 30 * time.Second
	pngMax      = 40 << 20
	pdfMax      = 50 << 20
	slots       = 2
	slotWait    = 10 * time.Second
	maxPixels   = 16_000_000
	maxWindow   = 25_000_000
	docWindowH  = 6000
	retinaScale = 2
)

var (
	ErrUnsupported = errors.New("export: format not supported for this page")
	ErrNoSlides    = errors.New("Không có slide nào")
	ErrUserBusy    = errors.New("Đang xuất một file khác")
	ErrBusy        = errors.New("Máy chủ đang bận")
	ErrOff         = errors.New("export: Chrome is off")
	ErrTooLarge    = errors.New("Artboard quá lớn để xuất")
)

// Message maps an Export error to an HTTP status and a client message; unknown errors never leak their text.
func Message(err error) (status int, msg string) {
	switch {
	case errors.Is(err, ErrUnsupported):
		return http.StatusNotFound, "Không xuất được định dạng này"
	case errors.Is(err, pages.ErrNotFound):
		return http.StatusNotFound, "Không tìm thấy trang"
	case errors.Is(err, ErrNoSlides):
		return http.StatusConflict, ErrNoSlides.Error()
	case errors.Is(err, ErrUserBusy):
		return http.StatusTooManyRequests, ErrUserBusy.Error()
	case errors.Is(err, ErrBusy):
		return http.StatusServiceUnavailable, ErrBusy.Error()
	case errors.Is(err, ErrOff):
		return http.StatusServiceUnavailable, "Chưa bật xuất file"
	case errors.Is(err, ErrTooLarge):
		return http.StatusRequestEntityTooLarge, ErrTooLarge.Error()
	}
	return http.StatusInternalServerError, "Xuất file thất bại"
}

// Result is one exported file; Filename has no extension, the caller adds the format's.
type Result struct {
	Data           []byte
	MIME, Filename string
}

// Deps are the page lookups export needs; Sign returns the URL Chrome loads, signed as thumbnails sign theirs.
type Deps struct {
	Access func(ctx context.Context, userID int64, pageID string) (pages.Page, error)
	Design func(ctx context.Context, userID int64, pageID string) ([]live.Record, error)
	Sign   func(ctx context.Context, p pages.Page) (string, error)
}

// Service runs exports under a global and a per-user limit.
type Service struct {
	c     thumbs.Capturer
	d     Deps
	slots chan struct{}
	wait  time.Duration
	mu    sync.Mutex
	busy  map[int64]bool

	onResult func(error)
}

// New returns a service; a nil Capturer turns export off.
func New(c thumbs.Capturer, d Deps) *Service {
	return &Service{c: c, d: d, slots: make(chan struct{}, slots), wait: slotWait, busy: map[int64]bool{}}
}

// Enabled reports whether Chrome is available.
func (s *Service) Enabled() bool { return s != nil && s.c != nil }

// Formats lists the formats a live kind ("" for plain) supports.
func Formats(liveKind string) []string {
	switch liveKind {
	case "", design.Kind.Name:
		return []string{"pdf", "png"}
	case live.Board.Name, sheet.Kind.Name:
		return []string{"png"}
	case doc.Kind.Name:
		return []string{"pdf"}
	case tasks.Kind.Name:
		return []string{"pdf", "png"}
	}
	return nil
}

type job struct {
	shot thumbs.Shot
	frag string
	name string
	trim bool
}

// Export renders pageID's current version for userID, who must be able to view it.
func (s *Service) Export(ctx context.Context, userID int64, pageID, format, artboard string) (Result, error) {
	p, j, err := s.prepare(ctx, userID, pageID, format, artboard)
	if err != nil {
		return Result{}, err
	}
	release, err := s.acquire(ctx, userID)
	if err != nil {
		return Result{}, err
	}
	defer release()
	u, err := s.d.Sign(ctx, p)
	if err != nil {
		return Result{}, err
	}
	data, err := s.render(ctx, u, j)
	if s.onResult != nil && ctx.Err() == nil {
		s.onResult(err)
	}
	if err != nil {
		return Result{}, err
	}
	mime := "image/png"
	if j.shot.PDF {
		mime = "application/pdf"
	}
	return Result{Data: data, MIME: mime, Filename: j.name}, nil
}

func (s *Service) render(ctx context.Context, u string, j job) ([]byte, error) {
	// Chrome prints error pages too, so check the content server answers with the page first.
	if pf, ok := s.c.(thumbs.Preflighter); ok {
		if err := pf.Preflight(ctx, u); err != nil {
			return nil, fmt.Errorf("export: preflight: %w", err)
		}
	}
	data, err := s.c.Capture(ctx, u+j.frag, j.shot)
	if err != nil {
		return nil, fmt.Errorf("export: capture: %w", err)
	}
	if j.trim {
		return trimPNG(data)
	}
	return data, nil
}

// OnResult gets every render's outcome, nil on success; access, format and busy errors are not renders. Call it before serving.
func (s *Service) OnResult(f func(error)) { s.onResult = f }

// Check runs Export's checks (enabled, access, format, slides, artboard size) without rendering.
func (s *Service) Check(ctx context.Context, userID int64, pageID, format, artboard string) error {
	_, _, err := s.prepare(ctx, userID, pageID, format, artboard)
	return err
}

func (s *Service) prepare(ctx context.Context, userID int64, pageID, format, artboard string) (pages.Page, job, error) {
	if s.c == nil {
		return pages.Page{}, job{}, ErrOff
	}
	p, err := s.d.Access(ctx, userID, pageID)
	if err != nil {
		return pages.Page{}, job{}, err
	}
	if !slices.Contains(Formats(p.LiveKind), format) {
		return pages.Page{}, job{}, ErrUnsupported
	}
	j, err := s.plan(ctx, userID, p, format, artboard)
	return p, j, err
}

func (s *Service) plan(ctx context.Context, userID int64, p pages.Page, format, artboard string) (job, error) {
	pdf := thumbs.Shot{PDF: true, Timeout: timeout, MaxBytes: pdfMax}
	png := thumbs.Shot{W: 1600, H: 1000, Scale: retinaScale, Timeout: timeout, MaxBytes: pngMax}
	switch {
	case (p.LiveKind == "" || p.LiveKind == doc.Kind.Name || p.LiveKind == tasks.Kind.Name) && format == "pdf":
		return job{shot: pdf, name: p.Title}, nil
	case p.LiveKind == "":
		png.W, png.H = 1280, 800
		return job{shot: png, name: p.Title}, nil
	case p.LiveKind != design.Kind.Name:
		return job{shot: png, name: p.Title}, nil
	}
	if format == "png" && !live.ValidID(artboard) {
		return job{}, ErrUnsupported
	}
	recs, err := s.d.Design(ctx, userID, p.ID)
	if err != nil {
		return job{}, err
	}
	d := design.Load(recs)
	if format == "pdf" {
		if !slices.ContainsFunc(d.Artboards(), func(a design.Artboard) bool { return a.Kind == "slide" }) {
			return job{}, ErrNoSlides
		}
		return job{shot: pdf, frag: "#print=slides", name: p.Title}, nil
	}
	a, ok := d.ByID(artboard)
	if !ok {
		return job{}, ErrUnsupported
	}
	png.W, png.H = int(math.Ceil(a.W)), int(math.Ceil(a.H))
	doc := a.Kind == "doc"
	if doc {
		// Docs grow past their stored height (window capped so wide docs fit); blank rows below the content are trimmed afterwards.
		png.H = max(png.H, min(docWindowH, maxWindow/png.W))
	}
	if png.W*png.H > maxWindow {
		return job{}, ErrTooLarge
	}
	// Scale follows the render window, not the stored size, so tall doc windows stay @1 within memory and the PNG cap.
	if png.W*png.H*retinaScale*retinaScale > maxPixels {
		png.Scale = 1
	}
	return job{shot: png, frag: "#only=" + url.QueryEscape(a.ID), name: a.Name, trim: doc}, nil
}

// acquire takes the user's single slot, then a global one, waiting at most s.wait for the latter.
func (s *Service) acquire(ctx context.Context, userID int64) (func(), error) {
	s.mu.Lock()
	if s.busy[userID] {
		s.mu.Unlock()
		return nil, ErrUserBusy
	}
	s.busy[userID] = true
	s.mu.Unlock()
	free := func() {
		s.mu.Lock()
		delete(s.busy, userID)
		s.mu.Unlock()
	}
	t := time.NewTimer(s.wait)
	defer t.Stop()
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots; free() }, nil
	case <-t.C:
		free()
		return nil, ErrBusy
	case <-ctx.Done():
		free()
		return nil, ctx.Err()
	}
}
