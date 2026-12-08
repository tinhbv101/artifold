package livedata

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"teampages/internal/notion"
)

// ServeData answers GET /t/<token>/_data/<name>; the content handler has already checked the token.
func (s *Service) ServeData(w http.ResponseWriter, r *http.Request, pageID, name string) {
	start := time.Now()
	status, rows, hit := s.serve(w, r, pageID, name)
	log.Printf("data page=%s source=%s status=%d rows=%d cache_hit=%t dur=%s",
		pageID, name, status, rows, hit, time.Since(start).Round(time.Millisecond))
}

func (s *Service) serve(w http.ResponseWriter, r *http.Request, pageID, name string) (status, rows int, hit bool) {
	src, token, status, msg := s.lookup(r.Context(), pageID, name)
	if status != http.StatusOK {
		writeError(w, status, msg)
		return status, 0, false
	}
	res, hit, err := s.cache.get(cacheKey{pageID, name, src.DataSourceID, strings.Join(src.Properties, "\x00")}, s.now(), func() (result, error) {
		// Detached from the leader's request so one client leaving does not fail every waiter.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), s.timeout)
		defer cancel()
		rows, truncated, err := s.nc.Query(ctx, token, src.DataSourceID, src.Properties, maxRows)
		return result{rows: rows, truncated: truncated, at: s.now()}, err
	})
	if err != nil {
		status, msg := fetchError(err)
		writeError(w, status, msg)
		return status, 0, hit
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{
		"source": name, "fetched_at": res.at.UTC().Format(time.RFC3339), "truncated": res.truncated, "rows": res.rows,
	})
	return http.StatusOK, len(res.rows), hit
}

// lookup runs on every request, cached or not, so a trashed page or a removed connection stops data at once.
func (s *Service) lookup(ctx context.Context, pageID, name string) (Source, string, int, string) {
	var owner int64
	err := s.db.QueryRowContext(ctx, `SELECT owner_id FROM pages WHERE id = ? AND deleted_at IS NULL`, pageID).Scan(&owner)
	if errors.Is(err, sql.ErrNoRows) {
		return Source{}, "", http.StatusNotFound, "page not found"
	}
	src := Source{Name: name}
	var props string
	if err == nil {
		err = s.db.QueryRowContext(ctx, `SELECT data_source_id, properties FROM page_data_sources WHERE page_id = ? AND name = ?`,
			pageID, name).Scan(&src.DataSourceID, &props)
		if errors.Is(err, sql.ErrNoRows) {
			return Source{}, "", http.StatusNotFound, "unknown data source"
		}
	}
	if err == nil {
		err = json.Unmarshal([]byte(props), &src.Properties)
	}
	var token string
	if err == nil {
		token, err = s.token(ctx, owner)
	}
	switch {
	case errors.Is(err, ErrNotConnected):
		return Source{}, "", http.StatusConflict, "the page owner has not connected Notion"
	case errors.Is(err, notion.ErrUnreadable):
		return Source{}, "", http.StatusConflict, "the page owner must reconnect Notion"
	case err != nil:
		log.Printf("data page=%s source=%s: %v", pageID, name, err)
		return Source{}, "", http.StatusInternalServerError, "internal error"
	}
	return src, token, http.StatusOK, ""
}

// fetchError maps a Notion failure to a status and a message that never carries Notion's own text.
func fetchError(err error) (int, string) {
	var apiErr *notion.APIError
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "Notion timed out"
	case errors.As(err, &apiErr):
		return http.StatusBadGateway, "Notion request failed: " + apiErr.Error()
	}
	return http.StatusBadGateway, "Notion request failed"
}

func writeError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

// The data source id and properties are in the key so a changed source never serves the old rows.
type cacheKey struct{ page, name, dsID, props string }

type result struct {
	rows      []notion.Row
	truncated bool
	at        time.Time
	err       error // a failed fetch, kept for errTTL so a failing source does not hammer Notion
}

func (r result) expired(now time.Time) bool {
	ttl := cacheTTL
	if r.err != nil {
		ttl = errTTL
	}
	return now.Sub(r.at) >= ttl
}

type call struct {
	done chan struct{}
	res  result
	err  error
}

// cache keeps Notion results for cacheTTL, failures for errTTL, and collapses concurrent misses for one key into one fetch.
type cache struct {
	mu       sync.Mutex
	gen      int // bumped by clear so a fetch already running cannot store a stale result
	fresh    map[cacheKey]result
	inflight map[cacheKey]*call
}

func newCache() *cache {
	return &cache{fresh: map[cacheKey]result{}, inflight: map[cacheKey]*call{}}
}

// shortcut: any connection or source write clears the whole cache; use per-key invalidation if traffic grows.
func (c *cache) clear() {
	c.mu.Lock()
	c.gen++
	c.fresh = map[cacheKey]result{}
	c.inflight = map[cacheKey]*call{}
	c.mu.Unlock()
}

// get returns a cached result (hit true), joins a running fetch (hit true) or runs fetch itself.
func (c *cache) get(k cacheKey, now time.Time, fetch func() (result, error)) (result, bool, error) {
	c.mu.Lock()
	if r, ok := c.fresh[k]; ok && !r.expired(now) {
		c.mu.Unlock()
		return r, true, r.err
	}
	// shortcut: a full sweep per miss is fine for a few hundred keys; use an expiry heap if the cache grows.
	for key, r := range c.fresh {
		if r.expired(now) {
			delete(c.fresh, key)
		}
	}
	if cl, ok := c.inflight[k]; ok {
		c.mu.Unlock()
		<-cl.done
		return cl.res, true, cl.err
	}
	cl := &call{done: make(chan struct{})}
	c.inflight[k] = cl
	gen := c.gen
	c.mu.Unlock()

	// Deferred so a panicking fetch still releases its waiters and the in-flight slot.
	defer func() {
		c.mu.Lock()
		if c.gen == gen {
			delete(c.inflight, k)
			res := cl.res
			if cl.err != nil {
				res = result{at: now, err: cl.err}
			}
			c.fresh[k] = res
		}
		c.mu.Unlock()
		close(cl.done)
	}()
	cl.err = errors.New("data fetch panicked")
	cl.res, cl.err = fetch()
	return cl.res, false, cl.err
}
