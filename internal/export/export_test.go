package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

const frame = "http://content.example.test/t/tok/index.html"

type call struct {
	url  string
	shot thumbs.Shot
}

// fakeCapturer records calls; when gate is set, each call blocks until a value arrives and returns that error.
type fakeCapturer struct {
	mu      sync.Mutex
	calls   []call
	out     []byte
	started chan struct{}
	gate    chan error
}

func (f *fakeCapturer) Capture(ctx context.Context, url string, s thumbs.Shot) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call{url, s})
	f.mu.Unlock()
	if f.gate != nil {
		f.started <- struct{}{}
		if err := <-f.gate; err != nil {
			return nil, err
		}
	}
	return f.out, nil
}

func (f *fakeCapturer) last(t *testing.T) call {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		t.Fatal("nothing captured")
	}
	return f.calls[len(f.calls)-1]
}

func (f *fakeCapturer) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// rec builds a live record from a JSON object.
func rec(coll, id string, v map[string]any) live.Record {
	b, _ := json.Marshal(v)
	return live.Record{Coll: coll, ID: id, Data: b}
}

func designRecs() []live.Record {
	return []live.Record{
		rec("meta", "design", map[string]any{"title": "Deck", "order": []string{"s2", "s1", "big", "doc", "web"}}),
		rec("artboards", "s1", map[string]any{"name": "Intro", "kind": "slide", "w": 1920, "h": 1080}),
		rec("artboards", "s2", map[string]any{"name": "Cover", "kind": "slide", "w": 1920, "h": 1080}),
		rec("artboards", "big", map[string]any{"name": "Poster", "kind": "other", "w": 3000, "h": 3000}),
		rec("artboards", "doc", map[string]any{"name": "Spec", "kind": "doc", "w": 1200, "h": 1600}),
		rec("artboards", "web", map[string]any{"name": "Home", "kind": "web", "w": 1440, "h": 900}),
		rec("artboards", "dead", map[string]any{"name": "Old", "kind": "slide", "w": 1920, "h": 1080, "gone": 1}),
		rec("artboards", "c1:5", map[string]any{"name": "Made", "kind": "mobile", "w": 390, "h": 844}),
	}
}

type fixture struct {
	svc  *Service
	cap  *fakeCapturer
	page pages.Page
	recs []live.Record
}

// newFixture serves one page of kind to every user through fake deps.
func newFixture(t *testing.T, kind string) *fixture {
	t.Helper()
	f := &fixture{cap: &fakeCapturer{out: []byte("bytes")}, page: pages.Page{ID: "p1", Title: "Báo cáo", OwnerID: 7, CurrentVersion: 3, LiveKind: kind},
		recs: designRecs()}
	f.svc = New(f.cap, Deps{
		Access: func(_ context.Context, _ int64, id string) (pages.Page, error) {
			if id != f.page.ID {
				return pages.Page{}, pages.ErrNotFound
			}
			return f.page, nil
		},
		Design: func(context.Context, int64, string) ([]live.Record, error) { return f.recs, nil },
		Sign:   func(context.Context, pages.Page) (string, error) { return frame, nil },
	})
	return f
}

func TestFormats(t *testing.T) {
	for kind, want := range map[string]string{"": "pdf,png", "board": "png", "sheet": "png", "design": "pdf,png", "doc": "pdf", "unknown": ""} {
		if got := strings.Join(Formats(kind), ","); got != want {
			t.Errorf("Formats(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestExportPlainAndLive(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		kind, format string
		want         thumbs.Shot
		mime         string
	}{
		{"", "pdf", thumbs.Shot{PDF: true, Timeout: 30 * time.Second, MaxBytes: 50 << 20}, "application/pdf"},
		{"", "png", thumbs.Shot{W: 1280, H: 800, Scale: 2, Timeout: 30 * time.Second, MaxBytes: 40 << 20}, "image/png"},
		{"board", "png", thumbs.Shot{W: 1600, H: 1000, Scale: 2, Timeout: 30 * time.Second, MaxBytes: 40 << 20}, "image/png"},
		{"sheet", "png", thumbs.Shot{W: 1600, H: 1000, Scale: 2, Timeout: 30 * time.Second, MaxBytes: 40 << 20}, "image/png"},
		{"doc", "pdf", thumbs.Shot{PDF: true, Timeout: 30 * time.Second, MaxBytes: 50 << 20}, "application/pdf"},
	} {
		f := newFixture(t, tc.kind)
		res, err := f.svc.Export(ctx, 1, "p1", tc.format, "")
		if err != nil {
			t.Fatalf("%s %s: %v", tc.kind, tc.format, err)
		}
		c := f.cap.last(t)
		if c.url != frame || c.shot != tc.want {
			t.Errorf("%s %s: captured %q %+v, want %+v", tc.kind, tc.format, c.url, c.shot, tc.want)
		}
		if string(res.Data) != "bytes" || res.MIME != tc.mime || res.Filename != "Báo cáo" {
			t.Errorf("%s %s: result %q %q %q", tc.kind, tc.format, res.Data, res.MIME, res.Filename)
		}
	}
}

func TestExportUnsupported(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ kind, format, artboard string }{
		{"board", "pdf", ""}, {"sheet", "pdf", ""}, {"doc", "png", ""}, {"", "jpg", ""}, {"", "", ""},
		{"design", "png", ""}, {"design", "png", "nope"}, {"design", "png", "dead"}, {"design", "png", "a/b"}, {"design", "png", strings.Repeat("a", 41)},
	} {
		f := newFixture(t, tc.kind)
		if _, err := f.svc.Export(ctx, 1, "p1", tc.format, tc.artboard); !errors.Is(err, ErrUnsupported) {
			t.Errorf("%+v: err = %v, want ErrUnsupported", tc, err)
		}
		if f.cap.count() != 0 {
			t.Errorf("%+v: captured", tc)
		}
	}
}

func TestExportOff(t *testing.T) {
	svc := New(nil, Deps{})
	if svc.Enabled() {
		t.Error("Enabled with no capturer")
	}
	if (*Service)(nil).Enabled() {
		t.Error("nil service Enabled")
	}
	if _, err := svc.Export(context.Background(), 1, "p1", "pdf", ""); !errors.Is(err, ErrOff) {
		t.Errorf("err = %v, want ErrOff", err)
	}
	if !newFixture(t, "").svc.Enabled() {
		t.Error("not Enabled with a capturer")
	}
}

func TestExportDesign(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "design")
	f.cap.out = encodePNG(t, rows(10, 5, 5))
	png := thumbs.Shot{Timeout: 30 * time.Second, MaxBytes: 40 << 20}
	for _, tc := range []struct {
		artboard string
		w, h     int
		scale    float64
		name     string
	}{
		{"s1", 1920, 1080, 2, "Intro"},
		{"web", 1440, 900, 2, "Home"},
		{"big", 3000, 3000, 1, "Poster"}, // 3000·3000·4 > 16 M px
		{"doc", 1200, 6000, 1, "Spec"},
		{"c1:5", 390, 844, 2, "Made"},
	} {
		res, err := f.svc.Export(ctx, 1, "p1", "png", tc.artboard)
		if err != nil {
			t.Fatalf("%s: %v", tc.artboard, err)
		}
		c := f.cap.last(t)
		want := png
		want.W, want.H, want.Scale = tc.w, tc.h, tc.scale
		if c.url != frame+"#only="+strings.ReplaceAll(tc.artboard, ":", "%3A") || c.shot != want {
			t.Errorf("%s: captured %q %+v, want %+v", tc.artboard, c.url, c.shot, want)
		}
		if res.Filename != tc.name || res.MIME != "image/png" {
			t.Errorf("%s: result %q %q", tc.artboard, res.Filename, res.MIME)
		}
	}

	res, err := f.svc.Export(ctx, 1, "p1", "pdf", "")
	if err != nil {
		t.Fatal(err)
	}
	c := f.cap.last(t)
	if c.url != frame+"#print=slides" || c.shot != (thumbs.Shot{PDF: true, Timeout: 30 * time.Second, MaxBytes: 50 << 20}) {
		t.Errorf("pdf: captured %q %+v", c.url, c.shot)
	}
	if res.Filename != "Báo cáo" || res.MIME != "application/pdf" {
		t.Errorf("pdf: result %q %q", res.Filename, res.MIME)
	}
}

func TestExportDocTaller(t *testing.T) {
	f := newFixture(t, "design")
	f.recs = []live.Record{rec("artboards", "doc", map[string]any{"name": "Long", "kind": "doc", "w": 800, "h": 7000})}
	f.cap.out = encodePNG(t, rows(800, 10, 0))
	if _, err := f.svc.Export(context.Background(), 1, "p1", "png", "doc"); err != nil {
		t.Fatal(err)
	}
	if s := f.cap.last(t).shot; s.W != 800 || s.H != 7000 {
		t.Errorf("window %dx%d, want 800x7000", s.W, s.H)
	}
}

func TestExportWideDocWindow(t *testing.T) {
	f := newFixture(t, "design")
	f.recs = []live.Record{rec("artboards", "doc", map[string]any{"name": "Wide", "kind": "doc", "w": 5000, "h": 1000})}
	f.cap.out = encodePNG(t, rows(10, 10, 0))
	if _, err := f.svc.Export(context.Background(), 1, "p1", "png", "doc"); err != nil {
		t.Fatal(err)
	}
	if s := f.cap.last(t).shot; s.W != 5000 || s.H != 5000 {
		t.Errorf("window %dx%d, want 5000x5000", s.W, s.H)
	}
}

// Check runs every Export check without rendering.
func TestCheck(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "design")
	if err := f.svc.Check(ctx, 1, "p1", "pdf", ""); err != nil {
		t.Errorf("design with slides: %v", err)
	}
	f.recs = []live.Record{rec("artboards", "w", map[string]any{"name": "Web", "kind": "web", "w": 1440, "h": 900})}
	if err := f.svc.Check(ctx, 1, "p1", "pdf", ""); !errors.Is(err, ErrNoSlides) {
		t.Errorf("no slides: err = %v", err)
	}
	if err := f.svc.Check(ctx, 1, "nope", "pdf", ""); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("no access: err = %v", err)
	}
	if f.cap.count() != 0 {
		t.Error("Check captured")
	}
	if err := New(nil, Deps{}).Check(ctx, 1, "p1", "pdf", ""); !errors.Is(err, ErrOff) {
		t.Errorf("off: err = %v", err)
	}
}

func TestExportDocTrimmed(t *testing.T) {
	f := newFixture(t, "design")
	f.cap.out = encodePNG(t, rows(40, 100, 500))
	res, err := f.svc.Export(context.Background(), 1, "p1", "png", "doc")
	if err != nil {
		t.Fatal(err)
	}
	if b := decodePNG(t, res.Data).Bounds(); b.Dx() != 40 || b.Dy() != 100 {
		t.Errorf("trimmed to %v, want 40x100", b)
	}
}

func TestExportNoSlides(t *testing.T) {
	f := newFixture(t, "design")
	f.recs = []live.Record{
		rec("artboards", "web", map[string]any{"name": "Home", "kind": "web", "w": 1440, "h": 900}),
		rec("artboards", "dead", map[string]any{"name": "Old", "kind": "slide", "w": 1920, "h": 1080, "gone": 1}),
	}
	if _, err := f.svc.Export(context.Background(), 1, "p1", "pdf", ""); !errors.Is(err, ErrNoSlides) {
		t.Errorf("err = %v, want ErrNoSlides", err)
	}
	if f.cap.count() != 0 {
		t.Error("captured")
	}
}

// Access runs against a real pages.Service so trash and sharing rules are the production ones.
func TestExportAccess(t *testing.T) {
	ctx := context.Background()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	store := auth.NewStore(d, "admin@example.test", time.Hour, time.Now)
	ps := pages.NewService(d, store, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, nil, time.Now)
	user := func(email string) auth.User {
		if err := store.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := store.UpsertUser(ctx, email, email, "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	owner, other := user("owner@example.test"), user("other@example.test")
	p, err := ps.Create(ctx, owner, "Page", []pages.File{{Path: "index.html", Data: []byte("hi")}})
	if err != nil {
		t.Fatal(err)
	}
	fc := &fakeCapturer{out: []byte("pdf")}
	var signed pages.Page
	svc := New(fc, Deps{Access: ps.Access, Sign: func(_ context.Context, p pages.Page) (string, error) { signed = p; return frame, nil }})

	if _, err := svc.Export(ctx, other.ID, p.ID, "pdf", ""); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("other user: err = %v, want ErrNotFound", err)
	}
	if _, err := svc.Export(ctx, owner.ID, p.ID, "pdf", ""); err != nil {
		t.Fatalf("owner: %v", err)
	}
	if signed.ID != p.ID || signed.CurrentVersion != 1 {
		t.Errorf("signed %+v", signed)
	}
	if err := ps.Delete(ctx, owner, p.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Export(ctx, owner.ID, p.ID, "pdf", ""); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("trashed: err = %v, want ErrNotFound", err)
	}
	if fc.count() != 1 {
		t.Errorf("captured %d times, want 1", fc.count())
	}
}

func TestExportLimits(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "")
	f.cap.started, f.cap.gate = make(chan struct{}, 4), make(chan error, 4)
	f.svc.wait = 50 * time.Millisecond

	errs := make(chan error, 2)
	go func() { _, err := f.svc.Export(ctx, 1, "p1", "pdf", ""); errs <- err }()
	<-f.cap.started
	if _, err := f.svc.Export(ctx, 1, "p1", "pdf", ""); !errors.Is(err, ErrUserBusy) {
		t.Errorf("same user while running: err = %v, want ErrUserBusy", err)
	}
	go func() { _, err := f.svc.Export(ctx, 2, "p1", "pdf", ""); errs <- err }()
	<-f.cap.started
	start := time.Now()
	if _, err := f.svc.Export(ctx, 3, "p1", "pdf", ""); !errors.Is(err, ErrBusy) {
		t.Errorf("third user: err = %v, want ErrBusy", err)
	}
	if waited := time.Since(start); waited < 50*time.Millisecond {
		t.Errorf("third user waited %v, want the full wait", waited)
	}

	f.cap.gate <- context.DeadlineExceeded
	f.cap.gate <- context.DeadlineExceeded
	for range 2 {
		if err := <-errs; !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("timed-out export: err = %v", err)
		}
	}
	// Both slots and both users are free again after the timeouts.
	for _, uid := range []int64{1, 2} {
		go func() { _, err := f.svc.Export(ctx, uid, "p1", "png", ""); errs <- err }()
		<-f.cap.started
	}
	f.cap.gate <- nil
	f.cap.gate <- nil
	for range 2 {
		if err := <-errs; err != nil {
			t.Errorf("after timeout: %v", err)
		}
	}
}

func TestExportWaitsForSlot(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "")
	f.cap.started, f.cap.gate = make(chan struct{}, 4), make(chan error, 4)
	f.svc.wait = 5 * time.Second
	errs := make(chan error, 3)
	for _, uid := range []int64{1, 2} {
		go func() { _, err := f.svc.Export(ctx, uid, "p1", "pdf", ""); errs <- err }()
		<-f.cap.started
	}
	go func() { _, err := f.svc.Export(ctx, 3, "p1", "pdf", ""); errs <- err }()
	time.Sleep(20 * time.Millisecond)
	f.cap.gate <- nil
	<-f.cap.started // the waiting export got the freed slot
	f.cap.gate <- nil
	f.cap.gate <- nil
	for range 3 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

// preflightCapturer fails the preflight, as when the content server answers with an error page.
type preflightCapturer struct {
	fakeCapturer
	err  error
	urls []string
}

func (p *preflightCapturer) Preflight(_ context.Context, url string) error {
	p.urls = append(p.urls, url)
	return p.err
}

func TestExportPreflight(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, "design")
	pc := &preflightCapturer{fakeCapturer: fakeCapturer{out: []byte("pdf")}, err: errors.New("preflight: status 429 from " + frame)}
	f.svc.c = pc
	_, err := f.svc.Export(ctx, 1, "p1", "pdf", "")
	if err == nil || pc.count() != 0 {
		t.Fatalf("failed preflight: err = %v, captured %d", err, pc.count())
	}
	if len(pc.urls) != 1 || pc.urls[0] != frame {
		t.Errorf("preflight urls = %q, want the frame without fragment", pc.urls)
	}
	if st, msg := Message(err); st != 500 || strings.Contains(msg, "429") {
		t.Errorf("Message = %d %q", st, msg)
	}
	// A slot is not held after the failure.
	pc.err = nil
	if _, err := f.svc.Export(ctx, 1, "p1", "pdf", ""); err != nil || pc.count() != 1 {
		t.Errorf("after preflight ok: err = %v, captured %d", err, pc.count())
	}
}

func TestExportTooLarge(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		kind string
		w, h float64
		err  error
	}{
		{"other", 5000, 5000, nil},
		{"other", 5001, 5000, ErrTooLarge},
		{"doc", 4100, 1000, nil},         // window 4100×6000 = 24.6 M
		{"doc", 4200, 1000, nil},         // window 4200×5952: a wide doc gets a shorter window
		{"doc", 10000, 1000, nil},        // window 10000×2500
		{"doc", 5000, 6000, ErrTooLarge}, // its own height still counts: 30 M
		{"slide", 10000, 10000, ErrTooLarge},
	} {
		f := newFixture(t, "design")
		f.cap.out = encodePNG(t, rows(4, 2, 2))
		f.recs = []live.Record{rec("artboards", "a", map[string]any{"name": "A", "kind": tc.kind, "w": tc.w, "h": tc.h})}
		_, err := f.svc.Export(ctx, 1, "p1", "png", "a")
		if !errors.Is(err, tc.err) && !(tc.err == nil && err == nil) {
			t.Errorf("%+v: err = %v", tc, err)
		}
		if tc.err != nil && f.cap.count() != 0 {
			t.Errorf("%+v: captured", tc)
		}
	}
}

func TestMessage(t *testing.T) {
	for _, tc := range []struct {
		err    error
		status int
		msg    string
	}{
		{ErrUnsupported, 404, "Không xuất được định dạng này"},
		{ErrNoSlides, 409, "Không có slide nào"},
		{ErrUserBusy, 429, "Đang xuất một file khác"},
		{ErrBusy, 503, "Máy chủ đang bận"},
		{ErrOff, 503, "Chưa bật xuất file"},
		{ErrTooLarge, 413, "Artboard quá lớn để xuất"},
		{pages.ErrNotFound, 404, "Không tìm thấy trang"},
		{fmt.Errorf("export: capture: %w", errors.New("chrome stderr: secret")), 500, "Xuất file thất bại"},
		{context.DeadlineExceeded, 500, "Xuất file thất bại"},
	} {
		if st, msg := Message(tc.err); st != tc.status || msg != tc.msg {
			t.Errorf("Message(%v) = %d %q, want %d %q", tc.err, st, msg, tc.status, tc.msg)
		}
	}
}
