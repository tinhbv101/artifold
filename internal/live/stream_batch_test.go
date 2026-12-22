package live

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestStreamBatchSendsWhatIsQueuedAtOnce(t *testing.T) {
	c := NewClient(Author{ID: 1}, true, false)
	presence, batch := Event{Name: "presence", Data: []byte("p")}, func(seq int64) Event { return Event{Name: "batch", Data: []byte("b"), Seq: seq} }
	var b streamBatch
	b.collect(c, presence, 5)
	if got, want := string(b.buf), "event: presence\ndata: p\n\n"; got != want {
		t.Fatalf("a lone cursor leaves %q, want %q", got, want)
	}
	c.ch <- presence
	c.ch <- batch(5)
	c.ch <- batch(7)
	b.collect(c, batch(6), 5)
	if got, want := string(b.buf), "event: presence\ndata: p\n\nevent: batch\ndata: b\n\nevent: presence\ndata: p\n\nevent: batch\ndata: b\n\n"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	var stale streamBatch
	stale.collect(c, batch(5), 5)
	if len(stale.buf) != 0 {
		t.Fatalf("a batch the hello covered leaves %q", stale.buf)
	}
}

func TestStreamBatchIsBounded(t *testing.T) {
	c := NewClient(Author{ID: 1}, true, false)
	big := Event{Name: "presence", Data: []byte(strings.Repeat("x", maxStreamBatch/2))}
	c.ch <- big
	c.ch <- big
	var b streamBatch
	b.collect(c, big, 0)
	if len(c.ch) != 1 {
		t.Fatalf("flushed with %d events left, want 1", len(c.ch))
	}
}

func TestQueuedEventsReachTheStreamInOrder(t *testing.T) {
	e := newHTTPEnv(t)
	c, h := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	start := time.Now()
	for i := range 20 {
		e.hub.Publish(e.page.ID, Event{Name: "presence", Data: []byte(`{"client":"x"}`)})
		e.hub.Publish(e.page.ID, Event{Name: "batch", Data: []byte(`{}`), Seq: h.Seq + int64(i) + 1})
	}
	for range 20 {
		c.next(t, "presence")
		c.next(t, "batch")
	}
	e.hub.Publish(e.page.ID, Event{Name: "presence", Data: []byte(`{"client":"x"}`)})
	c.next(t, "presence")
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("events took %v", took)
	}
}

func TestStreamBatchDropsAnOversizedBuffer(t *testing.T) {
	s := &Server{writeWait: time.Second}
	send := func(size int) int {
		var b streamBatch
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			b.buf = make([]byte, size)
			if err := s.flush(w, http.NewResponseController(w), &b); err != nil {
				t.Error(err)
			}
		}))
		defer srv.Close()
		res, err := http.Get(srv.URL)
		if err != nil {
			t.Fatal(err)
		}
		got, err := io.ReadAll(res.Body)
		res.Body.Close()
		if err != nil || len(got) != size {
			t.Fatalf("read %d of %d bytes: %v", len(got), size, err)
		}
		return cap(b.buf)
	}
	if kept := send(4 << 20); kept != 0 {
		t.Errorf("a stream keeps %d bytes after one big event", kept)
	}
	if kept := send(1 << 10); kept == 0 {
		t.Error("a small buffer is not reused")
	}
}

func TestLoneCursorsAreNotHeld(t *testing.T) {
	e := newHTTPEnv(t)
	c, _ := e.stream(t, e.memberTok(e.page.ID, e.viewer.ID), 0)
	const cursors = 20
	start := time.Now()
	for range cursors {
		e.hub.Publish(e.page.ID, Event{Name: "presence", Data: []byte(`{"client":"x"}`)})
		c.next(t, "presence")
	}
	if took := time.Since(start); took > cursors*20*time.Millisecond {
		t.Errorf("%d cursors sent one by one took %v", cursors, took)
	}
}
