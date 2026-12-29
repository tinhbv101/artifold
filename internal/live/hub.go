package live

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"
)

// clientBuffer bounds how far a stream may fall behind before the hub drops it; it reconnects with since.
const clientBuffer = 256

// Event is one pre-encoded SSE event. Public, when set, replaces Data for public-link viewers.
type Event struct {
	Name   string
	Data   []byte
	Public []byte
	Seq    int64   // batch seq, so a new stream can skip what its hello already covered
	Skip   *Client // the sender of a presence event
	To     int64   // the only member who gets the event; 0: everyone
}

// Client is one open stream.
type Client struct {
	ID      string
	Author  Author
	CanEdit bool
	Public  bool

	ch   chan Event
	done chan struct{}
	once sync.Once
}

func NewClient(a Author, canEdit, public bool) *Client {
	b := make([]byte, 8)
	rand.Read(b)
	return &Client{ID: hex.EncodeToString(b), Author: a, CanEdit: canEdit, Public: public,
		ch: make(chan Event, clientBuffer), done: make(chan struct{})}
}

func (c *Client) Events() <-chan Event  { return c.ch }
func (c *Client) Done() <-chan struct{} { return c.done }
func (c *Client) close()                { c.once.Do(func() { close(c.done) }) }
func (c *Client) payload(ev Event) []byte {
	if c.Public && ev.Public != nil {
		return ev.Public
	}
	return ev.Data
}

// window is a fixed one-second rate window.
type window struct {
	start time.Time
	n     int
}

func (w *window) allow(now time.Time, perSecond int) bool {
	if now.Sub(w.start) >= time.Second || now.Before(w.start) {
		w.start, w.n = now, 0
	}
	w.n++
	return w.n <= perSecond
}

type Hub struct {
	mu    sync.Mutex
	pages map[string]map[*Client]struct{}
}

func NewHub() *Hub { return &Hub{pages: map[string]map[*Client]struct{}{}} }

// Subscribe adds c to the page; the returned func removes it and is safe to call more than once.
func (h *Hub) Subscribe(pageID string, c *Client) func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pages[pageID] == nil {
		h.pages[pageID] = map[*Client]struct{}{}
	}
	h.pages[pageID][c] = struct{}{}
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.remove(pageID, c)
	}
}

func (h *Hub) remove(pageID string, c *Client) {
	c.close()
	if cs := h.pages[pageID]; cs != nil {
		delete(cs, c)
		if len(cs) == 0 {
			delete(h.pages, pageID)
		}
	}
}

// Publish never blocks: a client whose buffer is full is dropped.
func (h *Hub) Publish(pageID string, ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.pages[pageID] {
		if c == ev.Skip || ev.To != 0 && (c.Public || c.Author.ID != ev.To) {
			continue
		}
		select {
		case c.ch <- ev:
		default:
			h.remove(pageID, c)
		}
	}
}

// HasPublic reports whether a public viewer has the page open.
func (h *Hub) HasPublic(pageID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.pages[pageID] {
		if c.Public {
			return true
		}
	}
	return false
}

// PublishTo is Publish to the members only whom want picks; public viewers never get it.
func (h *Hub) PublishTo(pageID string, ev Event, want func(uid int64) bool) {
	for _, a := range h.Online(pageID) {
		if want(a.ID) {
			ev.To = a.ID
			h.Publish(pageID, ev)
		}
	}
}

// PublishPublic is Publish to the public viewers only.
func (h *Hub) PublishPublic(pageID string, ev Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.pages[pageID] {
		if !c.Public {
			continue
		}
		select {
		case c.ch <- ev:
		default:
			h.remove(pageID, c)
		}
	}
}

// CloseAll ends every stream of the page; it only touches memory, so it is safe in request callbacks.
func (h *Hub) CloseAll(pageID string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.pages[pageID] {
		h.remove(pageID, c)
	}
}

// Shutdown ends every stream so graceful server shutdown is not held up by them.
func (h *Hub) Shutdown() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, cs := range h.pages {
		for c := range cs {
			h.remove(id, c)
		}
	}
}

// Online lists the distinct signed-in users with an open stream on the page.
func (h *Hub) Online(pageID string) []Author { return h.online(pageID, false) }

// Editors lists the distinct users who can edit and have an open stream on the page.
func (h *Hub) Editors(pageID string) []Author { return h.online(pageID, true) }

func (h *Hub) online(pageID string, editors bool) []Author {
	h.mu.Lock()
	defer h.mu.Unlock()
	seen := map[int64]bool{}
	out := []Author{}
	for c := range h.pages[pageID] {
		if !c.Public && !seen[c.Author.ID] && (c.CanEdit || !editors) {
			seen[c.Author.ID] = true
			out = append(out, c.Author)
		}
	}
	return out
}

// client finds an open stream of the page by id.
func (h *Hub) client(pageID, id string) *Client {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.pages[pageID] {
		if c.ID == id {
			return c
		}
	}
	return nil
}
