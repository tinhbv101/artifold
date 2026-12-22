package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"time"
)

type record struct {
	Coll string          `json:"coll"`
	ID   string          `json:"id"`
	Data json.RawMessage `json:"data"`
}

type op struct {
	Op     string         `json:"op"`
	Coll   string         `json:"coll"`
	ID     string         `json:"id"`
	Data   any            `json:"data,omitempty"`
	Fields map[string]any `json:"fields,omitempty"`
}

type member struct {
	site    *site
	rec     *recorder
	account account
	index   int
	data    dataset
}

type hello struct {
	Seq       int64    `json:"seq"`
	LiveToken string   `json:"liveToken"`
	Snapshot  []record `json:"snapshot"`
	Me        struct {
		Client  string `json:"client"`
		CanEdit bool   `json:"canEdit"`
	} `json:"me"`
}

type conn struct {
	m        *member
	base     string
	snapshot []record
	stop     context.CancelFunc
	done     chan struct{}

	mu        sync.Mutex
	token     string
	client    string
	seq       int64
	onRefresh func()
}

var (
	frameSrc = regexp.MustCompile(`<iframe[^>]*\ssrc="([^"]+)"`)
	editMark = regexp.MustCompile(`lt(\d{10,20})m(\d+)z`)
	batchSeq = regexp.MustCompile(`^\{"seq":(\d+)`)
	cursorX  = []byte(`"cursor":{"x":`)
)

func (m *member) mark(at time.Time) string { return fmt.Sprintf("lt%dm%dz", at.UnixNano(), m.index) }

func (m *member) openPage(ctx context.Context, page string) (frame string, err error) {
	err = m.rec.timed(ctx, "open page", func() error {
		b, err := m.site.web(ctx, m.account, "/a/"+page, nil)
		if err != nil {
			return err
		}
		src := frameSrc.FindSubmatch(b)
		if src == nil {
			return errors.New("the page has no frame")
		}
		frame = html.UnescapeString(string(src[1]))
		_, err = m.site.do(ctx, http.MethodGet, frame, nil, nil)
		return err
	})
	return frame, err
}

func (m *member) open(ctx context.Context, page string) (*conn, error) {
	frame, err := m.openPage(ctx, page)
	if err != nil {
		return nil, err
	}
	u, err := url.Parse(frame)
	if err != nil {
		return nil, err
	}
	token, err := tokenOf(u.Path)
	if err != nil {
		return nil, err
	}
	ctx, stop := context.WithCancel(ctx)
	c := &conn{m: m, base: u.Scheme + "://" + u.Host + "/t/", token: token, stop: stop, done: make(chan struct{})}
	ready := make(chan error, 1)
	go c.listen(ctx, ready)
	if err := <-ready; err != nil {
		stop()
		return nil, err
	}
	return c, nil
}

func tokenOf(path string) (string, error) {
	parts := bytes.Split([]byte(path), []byte("/"))
	if len(parts) < 3 || string(parts[1]) != "t" {
		return "", fmt.Errorf("unexpected frame path %q", path)
	}
	return string(parts[2]), nil
}

func (c *conn) close() {
	c.stop()
	<-c.done
}

func (c *conn) listen(ctx context.Context, ready chan<- error) {
	defer close(c.done)
	first := ready
	for ctx.Err() == nil {
		err := c.stream(ctx, func() {
			if first != nil {
				first <- nil
				first = nil
			}
		})
		if first != nil {
			first <- err
			return
		}
		if ctx.Err() != nil {
			return
		}
		c.m.rec.fail("stream", fmt.Errorf("dropped: %w", err))
		sleep(ctx, time.Second)
	}
}

func (c *conn) stream(ctx context.Context, joined func()) error {
	start := time.Now()
	c.mu.Lock()
	at := c.base + c.token + "/_live/stream"
	if c.seq > 0 {
		at += "?since=" + strconv.FormatInt(c.seq, 10)
	}
	c.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, at, nil)
	if err != nil {
		return err
	}
	res, err := c.m.site.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 300))
		return &statusError{res.StatusCode, string(b)}
	}
	r := bufio.NewReaderSize(res.Body, 64<<10)
	var name string
	for {
		line, err := r.ReadBytes('\n')
		if err != nil {
			return err
		}
		if v, ok := bytes.CutPrefix(line, []byte("event: ")); ok {
			name = string(bytes.TrimSpace(v))
			continue
		}
		data, ok := bytes.CutPrefix(line, []byte("data: "))
		if !ok {
			continue
		}
		now := time.Now()
		if name != "hello" {
			c.receive(name, data, now)
			continue
		}
		var h hello
		if err := json.Unmarshal(data, &h); err != nil {
			return err
		}
		c.mu.Lock()
		c.token, c.client, c.seq = h.LiveToken, h.Me.Client, h.Seq
		c.mu.Unlock()
		if h.Snapshot != nil {
			c.snapshot = h.Snapshot
		}
		c.m.rec.always("join stream", now.Sub(start))
		joined()
	}
}

func (c *conn) receive(name string, data []byte, now time.Time) {
	switch name {
	case "batch":
		if s := batchSeq.FindSubmatch(data); s != nil {
			seq, _ := strconv.ParseInt(string(s[1]), 10, 64)
			c.mu.Lock()
			c.seq = max(c.seq, seq)
			c.mu.Unlock()
		}
		if at, from, ok := lastMark(data); ok && from != c.m.index {
			c.m.rec.add("edit reaches others", now.Sub(at))
		}
	case "presence":
		if i := bytes.Index(data, cursorX); i >= 0 {
			raw := data[i+len(cursorX):]
			if end := bytes.IndexAny(raw, ",}"); end > 0 {
				if ms, err := strconv.ParseFloat(string(raw[:end]), 64); err == nil {
					c.m.rec.add("cursor reaches others", now.Sub(c.m.rec.epoch.Add(time.Duration(ms*float64(time.Millisecond)))))
				}
			}
		}
	case "computed":
		c.mu.Lock()
		fn := c.onRefresh
		c.mu.Unlock()
		if fn != nil {
			fn()
		}
	}
}

func lastMark(data []byte) (at time.Time, from int, ok bool) {
	for _, m := range editMark.FindAllSubmatch(data, -1) {
		ns, err := strconv.ParseInt(string(m[1]), 10, 64)
		if err != nil {
			continue
		}
		if t := time.Unix(0, ns); t.After(at) {
			at, ok = t, true
			from, _ = strconv.Atoi(string(m[2]))
		}
	}
	return at, from, ok
}

func (c *conn) post(ctx context.Context, path string, body any) error {
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	c.mu.Lock()
	at := c.base + c.token + "/_live/" + path
	c.mu.Unlock()
	_, err = c.m.site.do(ctx, http.MethodPost, at, map[string]string{"Content-Type": "text/plain;charset=UTF-8"}, b)
	return err
}

func (c *conn) send(ctx context.Context, ops ...op) error {
	return c.post(ctx, "ops", map[string]any{"ops": ops})
}

func (c *conn) presence(ctx context.Context, at time.Time, selection ...string) error {
	c.mu.Lock()
	client := c.client
	c.mu.Unlock()
	if selection == nil {
		selection = []string{}
	}
	x := float64(at.Sub(c.m.rec.epoch).Microseconds()) / 1000
	return c.post(ctx, "presence", map[string]any{"client": client, "cursor": map[string]float64{"x": x, "y": float64(c.m.index)}, "selection": selection})
}

func (c *conn) computed(ctx context.Context) ([]byte, error) {
	c.mu.Lock()
	at := c.base + c.token + "/_live/computed"
	c.mu.Unlock()
	return c.m.site.do(ctx, http.MethodGet, at, nil, nil)
}

func sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
