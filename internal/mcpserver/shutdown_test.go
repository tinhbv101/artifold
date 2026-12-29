package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestStreamsEndWithTheServerButCallsFinish(t *testing.T) {
	done, end := context.WithCancel(context.Background())
	started, release := make(chan string, 2), make(chan struct{})
	h := endsWith(done, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- r.Method
		select {
		case <-r.Context().Done():
			w.WriteHeader(http.StatusGone)
		case <-release:
		}
	}))
	codes := map[string]chan int{http.MethodGet: make(chan int, 1), http.MethodPost: make(chan int, 1)}
	for method, code := range codes {
		go func() {
			w := httptest.NewRecorder()
			h.ServeHTTP(w, httptest.NewRequest(method, "/mcp", nil))
			code <- w.Code
		}()
		<-started
	}
	end()
	select {
	case code := <-codes[http.MethodGet]:
		if code != http.StatusGone {
			t.Errorf("stream = %d", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stream outlives the server")
	}
	select {
	case code := <-codes[http.MethodPost]:
		t.Fatalf("a call was cut: %d", code)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if code := <-codes[http.MethodPost]; code != http.StatusOK {
		t.Errorf("call = %d", code)
	}
}
