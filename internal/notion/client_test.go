package notion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const dsID = "0123456789abcdef0123456789abcdef"

func fakeClient(t *testing.T, h http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New()
	c.BaseURL = srv.URL
	return c
}

func page(i int) map[string]any {
	return map[string]any{
		"id": fmt.Sprintf("p%d", i), "url": "https://example.test/p", "created_time": "c", "last_edited_time": "e",
		"properties": map[string]any{"Name": map[string]any{"type": "title", "title": []any{map[string]any{"plain_text": fmt.Sprintf("row %d", i)}}}},
	}
}

func TestQueryPaginatesAndCaps(t *testing.T) {
	calls := 0
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != http.MethodPost || r.URL.Path != "/v1/data_sources/"+dsID+"/query" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Notion-Version"); got != "2026-03-11" {
			t.Errorf("Notion-Version = %q", got)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tok" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.URL.Query()["filter_properties"]; !slices.Equal(got, []string{"Name", "A&B"}) {
			t.Errorf("filter_properties = %q", got)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["page_size"] != float64(100) {
			t.Errorf("page_size = %v", body["page_size"])
		}
		wantCursor := map[int]any{1: nil, 2: "c1", 3: "c2"}[calls]
		if body["start_cursor"] != wantCursor {
			t.Errorf("call %d start_cursor = %v", calls, body["start_cursor"])
		}
		results := make([]any, 100)
		for i := range results {
			results[i] = page((calls-1)*100 + i)
		}
		json.NewEncoder(w).Encode(map[string]any{"results": results, "has_more": true, "next_cursor": fmt.Sprintf("c%d", calls)})
	})
	rows, truncated, err := c.Query(context.Background(), "tok", dsID, []string{"Name", "A&B"}, 250)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 250 || !truncated || calls != 3 {
		t.Fatalf("rows=%d truncated=%v calls=%d", len(rows), truncated, calls)
	}
	if r := rows[249]; r.ID != "p249" || r.URL == "" || r.CreatedTime != "c" || r.LastEditedTime != "e" || r.Props["Name"] != "row 249" {
		t.Errorf("last row = %+v", r)
	}
}

func TestQueryStopsWithoutMore(t *testing.T) {
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" {
			t.Errorf("query string = %q", r.URL.RawQuery)
		}
		json.NewEncoder(w).Encode(map[string]any{"results": []any{page(0)}, "has_more": false, "next_cursor": nil})
	})
	rows, truncated, err := c.Query(context.Background(), "tok", dsID, nil, 2000)
	if err != nil || len(rows) != 1 || truncated {
		t.Fatalf("rows=%d truncated=%v err=%v", len(rows), truncated, err)
	}
}

func TestQueryOneRowAsksForOne(t *testing.T) {
	var size any
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		size = body["page_size"]
		json.NewEncoder(w).Encode(map[string]any{"results": []any{page(0)}, "has_more": true, "next_cursor": "c1"})
	})
	if _, _, err := c.Query(context.Background(), "tok", dsID, nil, 1); err != nil {
		t.Fatal(err)
	}
	if size != float64(1) {
		t.Fatalf("page_size = %v, want 1", size)
	}
}

func TestQueryRejectsBadID(t *testing.T) {
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) { t.Error("must not call Notion") })
	if _, _, err := c.Query(context.Background(), "tok", "../users/me", nil, 10); err == nil {
		t.Fatal("want error")
	}
}

func TestQueryRetriesOnce429(t *testing.T) {
	for _, tc := range []struct {
		name      string
		limited   int
		wantErr   bool
		wantCalls int
	}{{"one 429", 1, false, 2}, {"two 429s", 2, true, 2}} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls <= tc.limited {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(http.StatusTooManyRequests)
					fmt.Fprint(w, `{"object":"error","status":429,"code":"rate_limited","message":"slow down"}`)
					return
				}
				fmt.Fprint(w, `{"results":[],"has_more":false}`)
			})
			_, _, err := c.Query(context.Background(), "tok", dsID, nil, 10)
			if calls != tc.wantCalls {
				t.Errorf("calls = %d", calls)
			}
			var apiErr *APIError
			if tc.wantErr && !(errors.As(err, &apiErr) && apiErr.Status == 429 && apiErr.Code == "rate_limited") {
				t.Fatalf("err = %v", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestResolveDatabaseFallback(t *testing.T) {
	const dbID = "fedcba9876543210fedcba9876543210"
	sources := `[{"id":"01234567-89ab-cdef-0123-456789abcdef","name":"Tasks"}]`
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/data_sources/" + dbID:
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"object":"error","status":404,"code":"object_not_found","message":"no"}`)
		case "/v1/databases/" + dbID:
			fmt.Fprintf(w, `{"id":%q,"data_sources":%s}`, dbID, sources)
		case "/v1/data_sources/" + dsID:
			fmt.Fprint(w, `{"id":"01234567-89ab-cdef-0123-456789abcdef","title":[{"plain_text":"Ta"},{"plain_text":"sks"}]}`)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
		}
	})
	ctx := context.Background()
	for _, ref := range []string{dsID, dbID} {
		id, title, err := c.Resolve(ctx, "tok", ref)
		if err != nil || id != dsID || title != "Tasks" {
			t.Fatalf("Resolve(%s) = %q, %q, %v", ref, id, title, err)
		}
	}
	sources = `[{"id":"a","name":"A"},{"id":"b","name":"B"}]`
	if _, _, err := c.Resolve(ctx, "tok", dbID); !errors.Is(err, ErrAmbiguous) {
		t.Fatalf("err = %v, want ErrAmbiguous", err)
	}
}

func TestAPIErrorDropsMessage(t *testing.T) {
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"object":"error","status":401,"code":"unauthorized","message":"API token tok is invalid"}`)
	})
	_, err := c.Me(context.Background(), "tok")
	if err == nil || strings.Contains(err.Error(), "tok") || err.Error() != "notion: 401 unauthorized" {
		t.Fatalf("err = %v", err)
	}
}

func TestMe(t *testing.T) {
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/users/me" {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		fmt.Fprint(w, `{"type":"bot","bot":{"workspace_name":"Acme"}}`)
	})
	ws, err := c.Me(context.Background(), "tok")
	if err != nil || ws != "Acme" {
		t.Fatalf("Me = %q, %v", ws, err)
	}
}

func TestQuery429HonorsContext(t *testing.T) {
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "999999999999")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, _, err := c.Query(ctx, "tok", dsID, nil, 10); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("retry wait ignored the context")
	}
	if got := retryAfter("999999999999"); got != 5*time.Second {
		t.Fatalf("retryAfter clamp = %v", got)
	}
}

func TestQueryStopsOnStuckCursor(t *testing.T) {
	for _, tc := range []struct {
		name    string
		results []any
	}{{"same cursor", []any{page(0)}}, {"empty page", []any{}}} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls > 5 {
					t.Error("unbounded paging")
					w.WriteHeader(http.StatusInternalServerError)
					return
				}
				json.NewEncoder(w).Encode(map[string]any{"results": tc.results, "has_more": true, "next_cursor": "same"})
			})
			_, truncated, err := c.Query(context.Background(), "tok", dsID, nil, 2000)
			if err != nil || truncated || calls > 2 {
				t.Fatalf("calls=%d truncated=%v err=%v", calls, truncated, err)
			}
		})
	}
}

func TestQueryRejectsNonPositiveMax(t *testing.T) {
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) { t.Error("must not call Notion") })
	for _, n := range []int{0, -1} {
		if _, _, err := c.Query(context.Background(), "tok", dsID, nil, n); err == nil {
			t.Errorf("maxRows %d: want error", n)
		}
	}
}

func TestOversizedBodyIsDecodeError(t *testing.T) {
	old := maxBody
	maxBody = 64
	t.Cleanup(func() { maxBody = old })
	c := fakeClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"type":"bot","bot":{"workspace_name":%q}}`, strings.Repeat("x", 100))
	})
	if _, err := c.Me(context.Background(), "tok"); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Fatalf("err = %v", err)
	}
}
