package live

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
)

type formAccess struct{ testAccess }

func (formAccess) PublicLiveKind(context.Context, string, int64) (string, error) {
	return formKind, nil
}

func (formAccess) Access(context.Context, int64, string) (pages.Page, error) {
	return pages.Page{LiveKind: formKind}, nil
}

const uploadStart = "--b\r\nContent-Disposition: form-data; name=\"visit\"\r\n\r\n" + "0123456789abcdef0123456789abcdef" +
	"\r\n--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.txt\"\r\n\r\n"

const uploadBody = uploadStart + "x\r\n--b--\r\n"

type uploadEnv struct {
	*httpEnv
	srv *Server
}

func newUploadEnv(t *testing.T, accepts func(field string) (int, any)) uploadEnv {
	t.Helper()
	e := newHTTPEnv(t)
	srv := NewServer(NewStore(e.srv.store.db, e.clock.now), e.hub, formAccess{testAccess{e.ps, e.users}}, e.key, []Kind{{Name: formKind}}, e.clock.now)
	srv.OnFormSubmit(func(context.Context, string, Submitter, map[string]json.RawMessage) (int, any) {
		return http.StatusCreated, nil
	})
	srv.OnFormFile(FormFileHandlers{
		Accepts: func(_ context.Context, _ string, _ Submitter, field string) (int, any) { return accepts(field) },
		Upload: func(_ context.Context, _ string, _ Submitter, up FormUpload) (int, any) {
			if _, err := io.Copy(io.Discard, up.Body); err != nil {
				return http.StatusBadRequest, map[string]any{}
			}
			return http.StatusCreated, map[string]any{}
		},
		Drop: func(context.Context, string, Submitter, string) (int, any) { return http.StatusOK, map[string]any{} },
	})
	return uploadEnv{e, srv}
}

func takesAll(string) (int, any) { return 0, nil }

func (e uploadEnv) request(tok, ip string, body io.Reader) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/t/"+tok+"/_live/form-file?field=q", body)
	r.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	r.RemoteAddr = ip + ":1"
	return r
}

func (e uploadEnv) visitor(page string) string {
	return content.Sign(e.key, content.Token{PageID: page, Version: 1, Exp: e.clock.now().Add(time.Minute), Public: true})
}

func (e uploadEnv) upload(page, ip string) int {
	tok := e.visitor(page)
	w := httptest.NewRecorder()
	e.srv.ServeLive(w, e.request(tok, ip, strings.NewReader(uploadBody)), tok, "form-file")
	return w.Code
}

type stalled struct {
	reading chan<- int
	release <-chan struct{}
	once    sync.Once
}

func (b *stalled) Read([]byte) (int, error) {
	b.once.Do(func() { b.reading <- 0 })
	<-b.release
	return 0, io.ErrUnexpectedEOF
}

func (e uploadEnv) stall(t *testing.T, n int, tok, ip string) (codes []int, finish func()) {
	t.Helper()
	events, release := make(chan int, 2*n), make(chan struct{})
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			w := httptest.NewRecorder()
			e.srv.ServeLive(w, e.request(tok, ip, &stalled{reading: events, release: release}), tok, "form-file")
			events <- w.Code
		})
	}
	for range n {
		codes = append(codes, <-events)
	}
	return codes, func() { close(release); wg.Wait() }
}

func TestUnfinishedUploadsOfOneSenderLeaveRoomForOthers(t *testing.T) {
	e := newUploadEnv(t, takesAll)
	member := content.SignLive(e.key, content.LiveToken{PageID: "p1", UserID: e.owner.ID, Exp: e.clock.now().Add(time.Hour)})
	for name, tok := range map[string]string{"visitor": e.visitor("p1"), "member": member} {
		codes, finish := e.stall(t, 8, tok, "192.0.2.1")
		slices.Sort(codes)
		if want := []int{0, 0, 429, 429, 429, 429, 429, 429}; !slices.Equal(codes, want) {
			t.Errorf("%s: 8 unfinished uploads = %v", name, codes)
		}
		if code := e.upload("p1", "192.0.2.2"); code != http.StatusCreated {
			t.Errorf("%s: another address = %d", name, code)
		}
		finish()
	}
	if code := e.upload("p1", "192.0.2.1"); code != http.StatusCreated {
		t.Errorf("after they ended = %d", code)
	}
}

func TestAFormThatTakesNoFilesDoesNotReadThem(t *testing.T) {
	e := newUploadEnv(t, func(field string) (int, any) {
		if field != "q" {
			t.Errorf("asked about %q", field)
		}
		return http.StatusForbidden, map[string]any{"error": "x"}
	})
	codes, finish := e.stall(t, 3, e.visitor("p1"), "192.0.2.1")
	defer finish()
	if !slices.Equal(codes, []int{403, 403, 403}) {
		t.Errorf("codes = %v", codes)
	}
}

type timed struct {
	*httptest.ResponseRecorder
	until []time.Duration
}

func (w *timed) SetReadDeadline(at time.Time) error {
	w.until = append(w.until, time.Until(at))
	return nil
}

func TestUploadDeadlineMovesOnlyWhileBytesArrive(t *testing.T) {
	e := newUploadEnv(t, takesAll)
	tok, w := e.visitor("p1"), &timed{ResponseRecorder: httptest.NewRecorder()}
	var early int
	body := io.MultiReader(strings.NewReader(uploadStart[:40]), readFunc(func([]byte) (int, error) { early = len(w.until); return 0, io.EOF }),
		strings.NewReader(uploadStart[40:]), iotest.OneByteReader(strings.NewReader(strings.Repeat("x", 9000)+"\r\n--b--\r\n")))
	e.srv.ServeLive(w, e.request(tok, "192.0.2.1", body), tok, "form-file")
	if w.Code != http.StatusCreated {
		t.Fatalf("upload = %d %s", w.Code, w.Body)
	}
	if early != 1 || w.until[0] > 10*time.Second {
		t.Errorf("before the file: %d deadlines, first %v", early, w.until[0])
	}
	if len(w.until) < 3 {
		t.Errorf("the deadline did not move with the bytes: %v", w.until)
	}
	for _, d := range w.until[1:] {
		if d > time.Minute {
			t.Errorf("a silent sender keeps its place for %v", d)
		}
	}
}

type readFunc func([]byte) (int, error)

func (f readFunc) Read(p []byte) (int, error) { return f(p) }

func TestOneAddressHasItsOwnDailyShareOfFormFiles(t *testing.T) {
	e := newUploadEnv(t, takesAll)
	for i := range 20 {
		e.clock.add(time.Minute)
		if code := e.upload("p1", "192.0.2.1"); code != http.StatusCreated {
			t.Fatalf("file %d = %d", i+1, code)
		}
	}
	e.clock.add(time.Minute)
	if code := e.upload("p1", "192.0.2.1"); code != http.StatusTooManyRequests {
		t.Errorf("file 21 of one address = %d", code)
	}
	for page, ip := range map[string]string{"p1": "192.0.2.2", "p2": "192.0.2.1"} {
		if code := e.upload(page, ip); code != http.StatusCreated {
			t.Errorf("%s from %s = %d", page, ip, code)
		}
	}
	e.clock.add(24 * time.Hour)
	if code := e.upload("p1", "192.0.2.1"); code != http.StatusCreated {
		t.Errorf("the next day = %d", code)
	}
}

func TestOneAddressHasADailyShareOverAllForms(t *testing.T) {
	e := newUploadEnv(t, takesAll)
	taken := 0
	for _, page := range []string{"p1", "p2", "p3", "p4", "p5"} {
		for range 20 {
			e.clock.add(4 * time.Second)
			if e.upload(page, "192.0.2.1") == http.StatusCreated {
				taken++
			}
		}
	}
	if taken != 60 {
		t.Errorf("one address sent %d files to five forms", taken)
	}
	if code := e.upload("p5", "192.0.2.2"); code != http.StatusCreated {
		t.Errorf("another address = %d", code)
	}
}
