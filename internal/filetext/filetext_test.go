package filetext

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/pages"
	"teampages/internal/thumbs"
)

type fakePDF struct {
	on    atomic.Bool
	calls atomic.Int32
	read  func(ctx context.Context, open func() (io.ReadCloser, error)) ([]string, error)
}

func (p *fakePDF) ReadsPDF() bool { return p.on.Load() }

func (p *fakePDF) ReadPDF(ctx context.Context, open func() (io.ReadCloser, error)) ([]string, error) {
	p.calls.Add(1)
	return p.read(ctx, open)
}

type env struct {
	t     *testing.T
	ps    *pages.Service
	owner auth.User
	page  pages.Page
	pdf   *fakePDF
	w     *Worker
}

func newEnv(t *testing.T, pdfOn bool) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	users := auth.NewStore(d, "owner@example.com", time.Hour, time.Now)
	ps := pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, nil, time.Now)
	e := &env{t: t, ps: ps, pdf: &fakePDF{}}
	if e.owner, err = users.UpsertUser(ctx, "owner@example.com", "Owner", ""); err != nil {
		t.Fatal(err)
	}
	if e.page, err = ps.Create(ctx, e.owner, "p", []pages.File{{Path: "index.html", Data: []byte("x")}}); err != nil {
		t.Fatal(err)
	}
	e.pdf.on.Store(pdfOn)
	e.w = New(ps, e.pdf)
	e.w.pause, e.w.idle = time.Millisecond, time.Hour
	return e
}

func (e *env) add(name, body string) {
	e.t.Helper()
	if _, err := e.ps.AddAttachment(context.Background(), e.owner, e.page.ID, name, strings.NewReader(body)); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) run() (stop func()) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { e.w.Run(ctx); close(done) }()
	stop = func() { cancel(); <-done }
	e.t.Cleanup(stop)
	return stop
}

func (e *env) until(want pages.FileCounts) {
	e.t.Helper()
	var got pages.FileCounts
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if got, _ = e.ps.FileCounts(context.Background()); got == want {
			return
		}
	}
	e.t.Fatalf("counts %+v, want %+v", got, want)
}

func (e *env) finds(q string, want int) {
	e.t.Helper()
	ms, err := e.ps.Matches(context.Background(), e.owner, pages.ListFilter{Tab: pages.TabAll, Query: q}, 20)
	if err != nil || len(ms) != want {
		e.t.Errorf("%q: %d matches %v, want %d", q, len(ms), err, want)
	}
}

func TestOldFilesAndNewUploadsAreRead(t *testing.T) {
	e := newEnv(t, true)
	e.pdf.read = func(_ context.Context, open func() (io.ReadCloser, error)) ([]string, error) {
		f, err := open()
		if err != nil {
			return nil, err
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		return []string{"trang đầu", string(b)}, err
	}
	e.add("a.csv", "tên,số\nkế hoạch,1")
	e.add("b.pdf", "%PDF-1.4 biên bản")
	e.run()
	e.until(pages.FileCounts{Done: 2})
	e.ps.OnAttachmentAdded(e.w.Wake)
	e.add("c.txt", "tệp mới tải lên")
	e.add("d.txt", "...")
	e.until(pages.FileCounts{Done: 3, Empty: 1})
	e.finds("kế hoạch", 1)
	e.finds("biên bản", 1)
	e.finds("tải lên", 1)
}

func TestPDFsWaitForChrome(t *testing.T) {
	e := newEnv(t, false)
	e.add("b.pdf", "%PDF-1.4")
	e.add("a.txt", "chữ")
	stop := e.run()
	e.until(pages.FileCounts{WaitingPDF: 1, Done: 1})
	stop()
	if n := e.pdf.calls.Load(); n != 0 {
		t.Errorf("%d PDF reads without Chrome", n)
	}
	e.pdf.on.Store(true)
	e.pdf.read = func(context.Context, func() (io.ReadCloser, error)) ([]string, error) {
		return []string{"xin chào"}, nil
	}
	e.run()
	e.until(pages.FileCounts{Done: 2})
}

func TestUnreadableFilesAreNotTriedForEver(t *testing.T) {
	for name, tt := range map[string]struct {
		read  func(context.Context, func() (io.ReadCloser, error)) ([]string, error)
		calls int32
	}{
		"refused": {func(context.Context, func() (io.ReadCloser, error)) ([]string, error) {
			return nil, thumbs.ErrPDFUnreadable
		}, 1},
		"no answer": {func(context.Context, func() (io.ReadCloser, error)) ([]string, error) {
			return nil, thumbs.ErrPDFNoAnswer
		}, 3},
		"panic": {func(context.Context, func() (io.ReadCloser, error)) ([]string, error) { panic("bad file") }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, true)
			e.pdf.read = tt.read
			e.add("b.pdf", "%PDF-1.4")
			e.add("a.txt", "chữ")
			e.run()
			e.until(pages.FileCounts{Done: 1, Unreadable: 1})
			if n := e.pdf.calls.Load(); n != tt.calls {
				t.Errorf("%d reads, want %d", n, tt.calls)
			}
		})
	}
}

func TestBrokenChromePausesPDFsOnly(t *testing.T) {
	e := newEnv(t, true)
	e.pdf.read = func(context.Context, func() (io.ReadCloser, error)) ([]string, error) {
		return nil, errors.New("chrome: exit 1")
	}
	e.add("a.txt", "chữ")
	e.add("b.pdf", "%PDF-1.4")
	e.run()
	e.until(pages.FileCounts{Done: 1, WaitingPDF: 1})
	time.Sleep(30 * time.Millisecond)
	if n := e.pdf.calls.Load(); n != 1 {
		t.Errorf("%d reads while Chrome is broken", n)
	}
}

func TestAFileSurvivesTwoRestartsButNotThree(t *testing.T) {
	for stops, want := range map[int]pages.FileCounts{2: {Done: 1}, 3: {Unreadable: 1}} {
		t.Run(fmt.Sprint(stops), func(t *testing.T) {
			e := newEnv(t, true)
			started := make(chan struct{}, 1)
			e.pdf.read = func(ctx context.Context, _ func() (io.ReadCloser, error)) ([]string, error) {
				started <- struct{}{}
				<-ctx.Done()
				return nil, ctx.Err()
			}
			e.add("b.pdf", "%PDF-1.4")
			for range stops {
				stop := e.run()
				<-started
				stop()
				e.until(pages.FileCounts{WaitingPDF: 1})
			}
			e.pdf.read = func(context.Context, func() (io.ReadCloser, error)) ([]string, error) {
				return []string{"xin chào"}, nil
			}
			e.run()
			e.until(want)
		})
	}
}

func TestAReadThatEndsDuringShutdownIsKept(t *testing.T) {
	e := newEnv(t, true)
	started := make(chan struct{}, 1)
	e.pdf.read = func(ctx context.Context, _ func() (io.ReadCloser, error)) ([]string, error) {
		started <- struct{}{}
		<-ctx.Done()
		return []string{"xin chào"}, nil
	}
	e.add("b.pdf", "%PDF-1.4")
	stop := e.run()
	<-started
	stop()
	e.until(pages.FileCounts{Done: 1})
}
