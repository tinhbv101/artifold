package livedata

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/notion"
)

func TestServeDataHappyPath(t *testing.T) {
	e := newEnv(t)
	_, id := e.ownerWithSource(t)
	rec := e.get(id, "tasks")
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q", got)
	}
	var body struct {
		Source    string       `json:"source"`
		FetchedAt string       `json:"fetched_at"`
		Truncated *bool        `json:"truncated"`
		Rows      []notion.Row `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Source != "tasks" || body.FetchedAt != "2026-12-08T09:30:00Z" || body.Truncated == nil || *body.Truncated {
		t.Errorf("body %+v", body)
	}
	if len(body.Rows) != 1 || body.Rows[0].ID != "r1" || body.Rows[0].Props["Name"] != "Ship v2" || body.Rows[0].Props["Points"] != 5.0 {
		t.Errorf("rows %+v", body.Rows)
	}
}

func TestServeDataStatuses(t *testing.T) {
	t.Run("trashed page", func(t *testing.T) {
		e := newEnv(t)
		owner, id := e.ownerWithSource(t)
		if err := e.ps.Delete(context.Background(), owner, id); err != nil {
			t.Fatal(err)
		}
		expectStatus(t, e.get(id, "tasks"), 404)
	})
	t.Run("missing page", func(t *testing.T) {
		e := newEnv(t)
		expectStatus(t, e.get("no-such-page", "tasks"), 404)
	})
	t.Run("unknown source", func(t *testing.T) {
		e := newEnv(t)
		_, id := e.ownerWithSource(t)
		expectStatus(t, e.get(id, "other"), 404)
	})
	t.Run("owner not connected", func(t *testing.T) {
		e := newEnv(t)
		owner, id := e.ownerWithSource(t)
		if err := e.svc.Disconnect(context.Background(), owner); err != nil {
			t.Fatal(err)
		}
		expectStatus(t, e.get(id, "tasks"), 409)
	})
	t.Run("notion 500", func(t *testing.T) {
		e := newEnv(t)
		_, id := e.ownerWithSource(t)
		e.fake.setQuery(func(w http.ResponseWriter, r *http.Request) {
			writeJSON(w, 500, map[string]string{"code": "internal_server_error"})
		})
		expectStatus(t, e.get(id, "tasks"), 502)
	})
	t.Run("notion too slow", func(t *testing.T) {
		e := newEnv(t)
		_, id := e.ownerWithSource(t)
		e.svc.timeout = 50 * time.Millisecond
		e.fake.setQuery(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		})
		expectStatus(t, e.get(id, "tasks"), 504)
	})
}

func expectStatus(t *testing.T, rec interface {
	Result() *http.Response
}, want int) {
	t.Helper()
	res := rec.Result()
	if res.StatusCode != want {
		t.Fatalf("status %d, want %d", res.StatusCode, want)
	}
	if ct := res.Header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("error Content-Type %q", ct)
	}
	if cc := res.Header.Get("Cache-Control"); cc != "no-store" {
		t.Errorf("error Cache-Control %q", cc)
	}
	var body struct{ Error string }
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil || body.Error == "" {
		t.Errorf("error body not JSON {error}: %v", err)
	}
}

func TestServeDataNotionErrorHidesDetails(t *testing.T) {
	e := newEnv(t)
	_, id := e.ownerWithSource(t)
	e.fake.setQuery(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 400, map[string]string{"code": "validation_error", "message": "boom " + r.Header.Get("Authorization")})
	})
	rec := e.get(id, "tasks")
	if rec.Code != 502 {
		t.Fatalf("status %d", rec.Code)
	}
	body := rec.Body.String()
	if strings.Contains(body, testToken) || strings.Contains(body, "boom") {
		t.Errorf("body leaks details: %s", body)
	}
	if !strings.Contains(errorOf(t, rec), "400") {
		t.Errorf("error should name the Notion status: %s", body)
	}
}

func TestServeDataCaches(t *testing.T) {
	e := newEnv(t)
	_, id := e.ownerWithSource(t)
	base := e.fake.queries.Load() // AddSource ran one check query
	for range 2 {
		expectOK(t, e.get(id, "tasks"))
	}
	if n := e.fake.queries.Load() - base; n != 1 {
		t.Fatalf("within 60 s: %d Notion calls, want 1", n)
	}
	e.clock.add(61 * time.Second)
	expectOK(t, e.get(id, "tasks"))
	if n := e.fake.queries.Load() - base; n != 2 {
		t.Fatalf("after 61 s: %d Notion calls, want 2", n)
	}
}

func expectOK(t *testing.T, rec interface{ Result() *http.Response }) {
	t.Helper()
	if c := rec.Result().StatusCode; c != 200 {
		t.Fatalf("status %d", c)
	}
}

func TestServeDataCollapsesConcurrentMisses(t *testing.T) {
	e := newEnv(t)
	_, id := e.ownerWithSource(t)
	base := e.fake.queries.Load()
	release := make(chan struct{})
	e.fake.setQuery(func(w http.ResponseWriter, r *http.Request) {
		<-release
		writeJSON(w, 200, queryAnswer)
	})
	var wg sync.WaitGroup
	codes := make([]int, 10)
	for i := range codes {
		wg.Go(func() { codes[i] = e.get(id, "tasks").Code })
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	for i, c := range codes {
		if c != 200 {
			t.Errorf("request %d: status %d", i, c)
		}
	}
	if n := e.fake.queries.Load() - base; n != 1 {
		t.Fatalf("%d Notion calls, want 1", n)
	}
}

func TestCacheDroppedOnConnectionChange(t *testing.T) {
	e := newEnv(t)
	owner, id := e.ownerWithSource(t)
	expectOK(t, e.get(id, "tasks"))
	if err := e.svc.Disconnect(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	expectStatus(t, e.get(id, "tasks"), 409)
}

// A fetch that started before a clear must not put its result back into the cache.
func TestCacheClearDuringFetch(t *testing.T) {
	c := newCache()
	k := cacheKey{"p", "tasks", dsA, ""}
	now := time.Unix(0, 0)
	started, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	go func() {
		c.get(k, now, func() (result, error) { close(started); <-release; return result{at: now}, nil })
		close(done)
	}()
	<-started
	c.clear()
	close(release)
	<-done
	calls := 0
	c.get(k, now, func() (result, error) { calls++; return result{at: now}, nil })
	if calls != 1 {
		t.Fatalf("fetch ran %d times after clear, want 1", calls)
	}
	_, _, err := c.get(k, now, func() (result, error) { return result{}, errors.New("must not run") })
	if err != nil {
		t.Fatalf("second get should hit the cache: %v", err)
	}
}

func TestUnreadableTokenIs409(t *testing.T) {
	e := newEnv(t)
	owner, id := e.ownerWithSource(t)
	other, err := notion.NewSealer([]byte("another-key"))
	if err != nil {
		t.Fatal(err)
	}
	enc, err := other.Seal(owner.ID, []byte(testToken))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE notion_connections SET token_enc = ? WHERE user_id = ?`, enc, owner.ID); err != nil {
		t.Fatal(err)
	}
	conn, err := e.svc.Connection(context.Background(), owner)
	if err != nil || !conn.Connected || !conn.Unreadable || conn.Workspace != "Acme" {
		t.Fatalf("Connection = %+v, %v", conn, err)
	}
	expectStatus(t, e.get(id, "tasks"), 409)
}

func TestRepointedSourceIsNotServedFromCache(t *testing.T) {
	e := newEnv(t)
	owner, id := e.ownerWithSource(t)
	expectOK(t, e.get(id, "tasks"))
	// Bypasses the cache clear so only the cache key can keep the old rows out.
	if _, err := e.db.Exec(`UPDATE page_data_sources SET data_source_id = ? WHERE page_id = ? AND name = 'tasks'`, dsB, id); err != nil {
		t.Fatal(err)
	}
	base := e.fake.queries.Load()
	expectOK(t, e.get(id, "tasks"))
	if n := e.fake.queries.Load() - base; n != 1 || e.fake.last() != dsB {
		t.Fatalf("after direct re-point: %d calls, last id %q", n, e.fake.last())
	}
	if _, err := e.svc.SetSources(context.Background(), owner, id, []SourceInput{{Name: "tasks", Notion: dsA}}); err != nil {
		t.Fatal(err)
	}
	expectOK(t, e.get(id, "tasks"))
	if e.fake.last() != dsA {
		t.Fatalf("after SetSources: last id %q, want %q", e.fake.last(), dsA)
	}
}

func TestServeDataCachesFailuresBriefly(t *testing.T) {
	e := newEnv(t)
	_, id := e.ownerWithSource(t)
	e.fake.setQuery(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 500, map[string]string{"code": "internal_server_error"})
	})
	base := e.fake.queries.Load()
	for range 2 {
		expectStatus(t, e.get(id, "tasks"), 502)
	}
	if n := e.fake.queries.Load() - base; n != 1 {
		t.Fatalf("within 10 s: %d Notion calls, want 1", n)
	}
	e.clock.add(11 * time.Second)
	expectStatus(t, e.get(id, "tasks"), 502)
	if n := e.fake.queries.Load() - base; n != 2 {
		t.Fatalf("after 11 s: %d Notion calls, want 2", n)
	}
	e.svc.cache.clear()
	expectStatus(t, e.get(id, "tasks"), 502)
	if n := e.fake.queries.Load() - base; n != 3 {
		t.Fatalf("after clear: %d Notion calls, want 3", n)
	}
}

func TestCacheMissEvictsExpired(t *testing.T) {
	c := newCache()
	now := time.Unix(0, 0)
	stale, fresh := cacheKey{"p", "old", dsA, ""}, cacheKey{"p", "new", dsA, ""}
	c.get(stale, now, func() (result, error) { return result{at: now}, nil })
	later := now.Add(cacheTTL + time.Second)
	c.get(fresh, later, func() (result, error) { return result{at: later}, nil })
	if _, ok := c.fresh[stale]; ok {
		t.Fatal("expired entry still cached after a miss")
	}
	if _, ok := c.fresh[fresh]; !ok {
		t.Fatal("new entry not cached")
	}
}

func TestChangedPropertiesAreNotServedFromCache(t *testing.T) {
	e := newEnv(t)
	owner, id := e.ownerWithSource(t)
	expectOK(t, e.get(id, "tasks"))
	// Bypasses the cache clear so only the cache key can keep the old rows out.
	if _, err := e.db.Exec(`UPDATE page_data_sources SET properties = '["Name"]' WHERE page_id = ? AND name = 'tasks'`, id); err != nil {
		t.Fatal(err)
	}
	base := e.fake.queries.Load()
	expectOK(t, e.get(id, "tasks"))
	if n := e.fake.queries.Load() - base; n != 1 || !slices.Equal(e.fake.lastProps(), []string{"Name"}) {
		t.Fatalf("after direct change: %d calls, filter_properties %q", n, e.fake.lastProps())
	}
	if _, err := e.svc.SetSources(context.Background(), owner, id, []SourceInput{{Name: "tasks", Notion: dsA, Properties: []string{"Points"}}}); err != nil {
		t.Fatal(err)
	}
	base = e.fake.queries.Load()
	expectOK(t, e.get(id, "tasks"))
	if n := e.fake.queries.Load() - base; n != 1 || !slices.Equal(e.fake.lastProps(), []string{"Points"}) {
		t.Fatalf("after SetSources: %d calls, filter_properties %q", n, e.fake.lastProps())
	}
}

func TestServeDataTruncatesAt2000(t *testing.T) {
	e := newEnv(t)
	_, id := e.ownerWithSource(t)
	page := queryAnswer["results"].([]any)[0]
	results := make([]any, 2100)
	for i := range results {
		results[i] = page
	}
	e.fake.setQuery(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"results": results, "has_more": false})
	})
	rec := e.get(id, "tasks")
	expectOK(t, rec)
	var body struct {
		Truncated bool         `json:"truncated"`
		Rows      []notion.Row `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Rows) != 2000 || !body.Truncated {
		t.Fatalf("rows=%d truncated=%v, want 2000 true", len(body.Rows), body.Truncated)
	}
}
