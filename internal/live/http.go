package live

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"teampages/internal/content"
	"teampages/internal/pages"
	"teampages/internal/runtimes"
)

const (
	LiveTokenTTL      = 12 * time.Hour
	lateStream        = 7 * 24 * time.Hour
	pingEvery         = 25 * time.Second
	maxBody           = 1 << 20
	maxPresenceBody   = 64 << 10
	maxLaserPoints    = 64
	batchesPerSecond  = 20
	presencePerSecond = 10
	writeWait         = 10 * time.Second
	maxStreamBatch    = 64 << 10
	maxStreamsPerPage = 100
	maxStreamsPerUser = 8  // per member per page
	maxPublicStreams  = 50 // per page
	publicName        = "Thành viên"
)

// ErrNotLive refuses writes to a page that is not a live page of a known kind.
var ErrNotLive = errors.New("trang này không phải bảng trắng hay bảng tính")

// NotLiveError is ErrNotLive for a page that is live under another kind, or not live ("").
type NotLiveError struct{ Kind string }

func (e *NotLiveError) Error() string        { return ErrNotLive.Error() }
func (e *NotLiveError) Is(target error) bool { return target == ErrNotLive }

var palette = []string{"#cd2b31", "#c2410c", "#946000", "#18794e", "#0f766e", "#0b68cb", "#8e4ec6", "#c2298a"}

func colorFor(uid int64) string {
	if uid < 0 {
		uid = -uid
	}
	return palette[uid%int64(len(palette))]
}

// colorForClient colours a public viewer by connection, so nothing links it to a user.
func colorForClient(id string) string {
	h := fnv.New32a()
	h.Write([]byte(id))
	return palette[h.Sum32()%uint32(len(palette))]
}

// Access is what the live routes need from pages and users; roles are always looked up, never trusted from tokens.
type Access interface {
	Access(ctx context.Context, userID int64, pageID string) (pages.Page, error)
	UserName(ctx context.Context, id int64) (string, error)
	PublicLiveKind(ctx context.Context, pageID string, linkGen int64) (string, error)
	PublicGuestLive(ctx context.Context, pageID string, linkGen int64) (pages.PublicPage, error)
	OwnerVersion(ctx context.Context, pageID string) (owner int64, version int, err error)
	VersionAuthor(ctx context.Context, pageID string, version int) (int64, error)
	FileOnDisk(id string, version int, path string) string
	PublicEmbedTitles(ctx context.Context, fromPage string) (map[string]string, error)
}

type Server struct {
	userLang func(ctx context.Context, userID int64) (string, error)
	store    *Store
	hub      *Hub
	pages    Access
	key      []byte
	kinds    map[string]Kind // written only before serving
	now      func() time.Time
	ping     time.Duration
	// writeWait bounds each stream write so a client that stops reading frees its goroutine.
	writeWait time.Duration

	writeMu sync.Mutex // keeps broadcasts in seq order
	// Guarded by writeMu: seeds not to retry, and seed attempts (for tests).
	seedFailed  map[seedKey]bool
	seedApplies int

	rateMu sync.Mutex
	rate   map[rateKey]*window

	reclaimMu   sync.Mutex
	reclaimNone map[string]int64 // page -> seq at which Reclaim found nothing to free

	streamMu sync.Mutex
	streams  map[string]*pageStreams

	onCommit func(pageID, kind string, a Author, res Result) // set once before serving
	onAudit  func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)
	onCopied func(ctx context.Context, tx *sql.Tx, from string, by int64, pageID, kind string, recs []Record) error

	hist history

	guest guestState

	form formState

	forgeFn ForgeFunc

	computeFn ComputeFunc

	polls Polls

	sessions sessionRequests
}

type seedKey struct {
	page    string
	version int
}

type rateKey struct {
	uid      int64
	page     string
	presence bool
}

// pageStreams counts a page's open stream handlers, which outlive their hub subscription until they return.
type pageStreams struct {
	total, public int
	users         map[int64]int
}

func NewServer(store *Store, hub *Hub, pages Access, key []byte, kinds []Kind, now func() time.Time) *Server {
	s := &Server{store: store, hub: hub, pages: pages, key: key, kinds: map[string]Kind{}, now: now, ping: pingEvery,
		writeWait: writeWait, rate: map[rateKey]*window{}, streams: map[string]*pageStreams{}, seedFailed: map[seedKey]bool{},
		reclaimNone: map[string]int64{}, sessions: sessionRequests{open: map[*sessionRequest]struct{}{}}}
	for _, k := range kinds {
		s.Register(k)
	}
	return s
}

// Register adds or replaces a kind; call it before serving.
func (s *Server) Register(k Kind) { s.kinds[k.Name], s.store.colls[k.Name] = k, k.Colls }

// Kind returns a registered kind by name.
func (s *Server) Kind(name string) (Kind, bool) {
	k, ok := s.kinds[name]
	return k, ok
}

// ServeLive answers /t/{tok}/_live/{rest}; it verifies the token itself.
func (s *Server) ServeLive(w http.ResponseWriter, r *http.Request, rawTok, rest string) {
	r, release, status := s.inSession(r, rawTok)
	defer release()
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	method := map[string]string{"stream": http.MethodGet, "ops": http.MethodPost, "presence": http.MethodPost, "checkpoint": http.MethodPost}[rest]
	switch {
	case rest == "library" || rest == "library/item" || rest == "library/delete":
		s.library(w, r, rawTok, rest)
	case rest == "guest-comments":
		s.guestComments(w, r, rawTok)
	case rest == "form-submit":
		s.formSubmit(w, r, rawTok)
	case rest == "form-result":
		s.formResult(w, r, rawTok)
	case rest == "form-file":
		s.formFile(w, r, rawTok)
	case rest == "form-file-drop":
		s.formFileDrop(w, r, rawTok)
	case rest == "import":
		s.importFile(w, r, rawTok)
	case rest == "embeds":
		s.embeds(w, r, rawTok)
	case rest == "forge":
		s.forge(w, r, rawTok)
	case rest == "refs":
		s.refs(w, r, rawTok)
	case rest == "computed":
		s.computed(w, r, rawTok)
	case rest == "polls":
		s.servePolls(w, r, rawTok)
	case strings.HasPrefix(rest, "draft/"):
		s.serveDraft(w, r, rawTok, strings.TrimPrefix(rest, "draft/"))
	case method == "":
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "not found"})
	case r.Method == http.MethodOptions:
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
		w.WriteHeader(http.StatusNoContent)
	case r.Method != method:
		w.Header().Set("Allow", method)
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	case rest == "stream":
		s.stream(w, r, rawTok)
	case rest == "ops":
		s.ops(w, r, rawTok)
	case rest == "checkpoint":
		s.checkpoint(w, r, rawTok)
	default:
		s.presence(w, r, rawTok)
	}
}

// authorize re-reads the viewer's access; status is 0 when the page is live and readable.
func (s *Server) authorize(ctx context.Context, pageID string, uid int64, public bool) (kind string, canEdit bool, status int) {
	a, status := s.authorizeTitled(ctx, pageID, uid, public, 0)
	return a.kind, a.canEdit, status
}

type access struct {
	kind, title     string
	canEdit, locked bool
}

func (s *Server) authorizeTitled(ctx context.Context, pageID string, uid int64, public bool, linkGen int64) (a access, status int) {
	var err error
	if public {
		a.kind, err = s.pages.PublicLiveKind(ctx, pageID, linkGen)
	} else {
		var p pages.Page
		p, err = s.pages.Access(ctx, uid, pageID)
		a = access{p.LiveKind, p.Title, p.MyRole >= pages.RoleEdit, p.LockedAt != nil}
	}
	switch _, known := s.kinds[a.kind]; {
	case errors.Is(err, pages.ErrNotFound):
		return access{}, http.StatusForbidden
	case err != nil:
		log.Printf("live access %s: %v", pageID, err)
		return access{}, http.StatusInternalServerError
	case a.kind == "" || !known:
		return access{}, http.StatusNotFound
	}
	return a, 0
}

func (s *Server) quota(ctx context.Context, pageID string, a Author, ops []Op) error {
	q, ok := s.pages.(interface {
		CheckLiveQuota(ctx context.Context, pageID string) error
	})
	if !ok || a.System() || !slices.ContainsFunc(ops, func(o Op) bool { return o.Op != "delete" }) {
		return nil
	}
	err := q.CheckLiveQuota(ctx, pageID)
	if qe := (*pages.QuotaError)(nil); errors.As(err, &qe) {
		return fmt.Errorf("%w: %s", ErrLimit, qe.Error())
	}
	return err
}

func (s *Server) viewOnly(ctx context.Context, pageID string, uid int64) bool {
	p, err := s.pages.Access(ctx, uid, pageID)
	return err != nil || p.ViewOnly
}

var statusText = map[int]string{
	http.StatusForbidden:           "không có quyền truy cập",
	http.StatusNotFound:            ErrNotLive.Error(),
	http.StatusInternalServerError: "lỗi máy chủ",
}

func (s *Server) author(ctx context.Context, uid int64) (Author, error) {
	name, err := s.pages.UserName(ctx, uid)
	return Author{ID: uid, Name: name}, err
}

type self struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Color      string `json:"color"`
	CanEdit    bool   `json:"canEdit"`
	CanSuggest bool   `json:"canSuggest,omitempty"`
	CanDraft   bool   `json:"canDraft,omitempty"`
	// CanComment is set on a locked page, where nobody edits or suggests.
	CanComment bool   `json:"canComment,omitempty"`
	Locked     bool   `json:"locked,omitempty"`
	Owner      bool   `json:"owner,omitempty"`
	Client     string `json:"client"`
}

type hello struct {
	Seq       int64     `json:"seq"`
	Me        self      `json:"me"`
	LiveToken string    `json:"liveToken,omitempty"`
	Page      string    `json:"page,omitempty"`
	Title     string    `json:"title,omitempty"`
	Snapshot  *[]Record `json:"snapshot,omitempty"`
	Changes   *[]Record `json:"changes,omitempty"`
	Final     bool      `json:"final,omitempty"` // no events follow; the client must not reconnect
	Draft     bool      `json:"draft,omitempty"`
	Now       int64     `json:"now"`
	// Applied lists the caller's own op ids, of those it asked about, that the page already holds.
	Applied []string `json:"applied,omitempty"`
	// Merge says that ops with a base are merged on this connection; without it they are plain writes.
	Merge bool `json:"merge,omitempty"`
	// Moves are the splits and joins after the seq the browser had.
	Moves []Move `json:"moves,omitempty"`
	// Paused says that a form takes no answers for now, because it or its answer sheet is locked.
	Paused bool `json:"paused,omitempty"`
	// Build names the page code this server gives out; a tab that loaded another one is out of date.
	Build string `json:"build,omitempty"`
}

type by struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color,omitempty"`
}

// acquireStream reserves a stream slot, or reports false when a cap is reached.
func (s *Server) acquireStream(pageID string, uid int64, public bool) (release func(), ok bool) {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	ps := s.streams[pageID]
	if ps == nil {
		ps = &pageStreams{users: map[int64]int{}}
	}
	if ps.total >= maxStreamsPerPage || (public && ps.public >= maxPublicStreams) ||
		(!public && ps.users[uid] >= maxStreamsPerUser) {
		return nil, false
	}
	s.streams[pageID] = ps
	ps.total++
	if public {
		ps.public++
	} else {
		ps.users[uid]++
	}
	return func() {
		s.streamMu.Lock()
		defer s.streamMu.Unlock()
		ps.total--
		if public {
			ps.public--
		} else if ps.users[uid]--; ps.users[uid] == 0 {
			delete(ps.users, uid)
		}
		if ps.total == 0 {
			delete(s.streams, pageID)
		}
	}, true
}

func (s *Server) openStreams(pageID string) int {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	if ps := s.streams[pageID]; ps != nil {
		return ps.total
	}
	return 0
}

func (s *Server) stream(w http.ResponseWriter, r *http.Request, rawTok string) {
	ctx, now := r.Context(), s.now()
	var pageID string
	var uid int64
	var exp time.Time
	var linkGen, session int64
	public, view, shell := false, false, false
	liveExp := now.Add(LiveTokenTTL)
	if lt, err := s.streamToken(rawTok, now); err == nil {
		pageID, uid, session, shell = lt.PageID, lt.UserID, lt.Session, lt.Shell
		if session == 0 {
			liveExp = lt.Exp
		}
	} else if ct, err := content.Verify(s.key, rawTok, now); err == nil && ct.Render {
		s.renderStream(w, r, ct.PageID, ct.RenderFor)
		return
	} else if err == nil && ct.Snapshot > 0 {
		s.snapshotStream(w, r, ct.PageID, ct.UserID, ct.Snapshot)
		return
	} else if err == nil && (ct.Public || ct.UserID > 0) {
		pageID, uid, session, public, exp, linkGen, view, shell = ct.PageID, ct.UserID, ct.Session, ct.Public, ct.Exp, ct.LinkGen, ct.View, ct.Shell
	} else {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return
	}
	at, status := s.authorizeTitled(ctx, pageID, uid, public, linkGen)
	kind, title, mayEdit := at.kind, at.title, at.canEdit && !view
	canEdit := mayEdit && !at.locked
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	a := Author{Name: publicName}
	h := hello{Title: title}
	if !public {
		var err error
		if a, err = s.author(ctx, uid); err != nil {
			log.Printf("live user %d: %v", uid, err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
			return
		}
		h.Page, h.Build = pageID, runtimes.Build
		if !view {
			h.LiveToken = content.SignLive(s.key, content.LiveToken{PageID: pageID, UserID: uid, Session: session, Exp: liveExp, Shell: shell})
		}
	}
	release, ok := s.acquireStream(pageID, uid, public)
	if !ok {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "quá nhiều kết nối tới trang này"})
		return
	}
	defer release()
	if err := s.seedCurrent(ctx, s.kinds[kind], pageID); err != nil {
		log.Printf("live seed %s: %v", pageID, err)
	}
	c := NewClient(a, canEdit, public)
	h.Me = self{ID: a.ID, Name: a.Name, Color: colorFor(a.ID), CanEdit: canEdit, Client: c.ID,
		Locked: at.locked}
	k := s.kinds[kind]
	suggests := !mayEdit && k.ViewerWrites && h.LiveToken != "" && !s.viewOnly(ctx, pageID, uid)
	h.Me.CanSuggest = suggests && !at.locked
	h.Me.CanComment = at.locked && h.LiveToken != "" && slices.Contains(k.Private, "comments") && (mayEdit || suggests)
	if !public && a.ID != 0 {
		if owner, _, err := s.pages.OwnerVersion(r.Context(), pageID); err == nil {
			h.Me.Owner = owner == a.ID
		}
	}
	if public {
		h.Me.Color = colorForClient(c.ID)
	}
	h.Merge = h.LiveToken != "" && shell && s.kinds[kind].Merge != nil
	h.Me.CanDraft = mayEdit && shell && s.kinds[kind].Draft != nil
	h.Draft = h.Me.CanDraft && s.HasDraft(ctx, uid, pageID)

	// Subscribe before reading so no batch committed in between is lost; hello's seq filters duplicates.
	unsubscribe := s.hub.Subscribe(pageID, c)
	// Every exit, including a failed access re-check, tells the others this cursor is gone.
	defer func() {
		unsubscribe()
		if !public {
			gone, _ := json.Marshal(map[string]any{"client": c.ID, "gone": true})
			s.hub.Publish(pageID, Event{Name: "presence", Data: gone})
		}
	}()
	if err := s.fillHello(ctx, pageID, r.URL.Query().Get("since"), s.kinds[kind], public, &h); err != nil {
		log.Printf("live hello %s: %v", pageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	if sent := r.URL.Query().Get("sent"); sent != "" && shell && !public {
		var err error
		if h.Applied, err = appliedOf(ctx, s.store.db, pageID, uid, sent); err != nil {
			log.Printf("live hello %s: %v", pageID, err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
			return
		}
	}
	if kind == formKind {
		form, sheet, err := pages.FormLocks(ctx, s.store.db, pageID)
		if err != nil {
			log.Printf("live hello %s: %v", pageID, err)
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
			return
		}
		h.Paused = form || sheet
	}
	h.Now = s.now().UnixMilli()
	data, err := json.Marshal(h)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}

	rc := startSSE(w)
	if s.sendEvent(w, rc, "hello", data) != nil {
		return
	}
	tick := time.NewTicker(s.ping)
	defer tick.Stop()
	var out streamBatch
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.Done():
			return
		case ev := <-c.Events():
			out.collect(c, ev, h.Seq)
			if s.flush(w, rc, &out) != nil {
				return
			}
		case <-tick.C:
			// Public viewers have no live token; the page reloads them with a fresh content token.
			if public && !s.now().Before(exp) {
				return
			}
			if session != 0 && !view && s.renewDue(now) {
				return
			}
			// Also catches access lost without an OnAccessChange, such as whitelist removal.
			if cur, st := s.authorizeTitled(ctx, pageID, uid, public, linkGen); st != 0 || cur.canEdit != at.canEdit || cur.locked != at.locked {
				return
			}
			if s.send(w, rc, []byte(": ping\n\n")) != nil {
				return
			}
		}
	}
}

// renderStream authorizes as the owner, sends a public viewer's final hello and ends; no hub subscription, so no presence.
func (s *Server) renderStream(w http.ResponseWriter, r *http.Request, pageID string, owner int64) {
	ctx := r.Context()
	kind, _, status := s.authorize(ctx, pageID, owner, false)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return
	}
	// No stream slot: it closes after hello, and a 429 would be captured as the thumbnail.
	if err := s.seedCurrent(ctx, s.kinds[kind], pageID); err != nil {
		log.Printf("live seed %s: %v", pageID, err)
	}
	c := NewClient(Author{Name: publicName}, false, true)
	h := hello{Final: true, Me: self{Name: publicName, Color: colorForClient(c.ID), Client: c.ID}}
	if err := s.fillHello(ctx, pageID, r.URL.Query().Get("since"), s.kinds[kind], true, &h); err != nil {
		log.Printf("live hello %s: %v", pageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	h.Now = s.now().UnixMilli()
	data, err := json.Marshal(h)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	s.sendEvent(w, startSSE(w), "hello", data)
}

func startSSE(w http.ResponseWriter) *http.ResponseController {
	hd := w.Header()
	hd.Set("Content-Type", "text/event-stream")
	hd.Set("Cache-Control", "no-store")
	hd.Set("X-Accel-Buffering", "no")
	rc := http.NewResponseController(w)
	// The server's read timeout would cut a long-lived stream; each write sets its own deadline in send.
	if err := rc.SetReadDeadline(time.Time{}); err != nil {
		log.Printf("live stream deadline: %v", err)
	}
	w.WriteHeader(http.StatusOK)
	return rc
}

// fillHello sends the changes after since when they can be replayed, else a full snapshot, as public viewers of a kind with Shown always get;
// public viewers get neither's private collections.
func (s *Server) fillHello(ctx context.Context, pageID, sinceRaw string, k Kind, public bool, h *hello) (err error) {
	filter := func(recs []Record) []Record {
		if public {
			return k.streamView(recs)
		}
		return recs
	}
	since, _ := strconv.ParseInt(sinceRaw, 10, 64)
	if public && k.Shown != nil {
		since = 0
	}
	defer func() {
		if err == nil && since > 0 && !public && k.Expand != nil {
			h.Moves, err = s.store.MovesSince(ctx, pageID, since, h.Seq)
		}
	}()
	if since > 0 {
		seq, recs, err := s.store.Since(ctx, pageID, since)
		if err != nil && !errors.Is(err, ErrStale) {
			return err
		}
		if err == nil && since <= seq {
			recs = filter(recs)
			h.Seq, h.Changes = seq, &recs
			return nil
		}
	}
	seq, recs, err := s.store.Snapshot(ctx, pageID)
	if err == nil && public {
		recs, err = k.ShownOf(recs)
	}
	recs = filter(recs)
	h.Seq, h.Snapshot = seq, &recs
	return err
}

func (s *Server) sendEvent(w http.ResponseWriter, rc *http.ResponseController, name string, data []byte) error {
	return s.send(w, rc, appendEvent(nil, name, data))
}

func appendEvent(buf []byte, name string, data []byte) []byte {
	return fmt.Appendf(buf, "event: %s\ndata: %s\n\n", name, data)
}

// streamBatch gathers the events already queued for a stream, in order, into one network write.
type streamBatch struct {
	buf []byte
}

func (b *streamBatch) collect(c *Client, ev Event, after int64) {
	for {
		if ev.Seq == 0 || ev.Seq > after {
			b.buf = appendEvent(b.buf, ev.Name, c.payload(ev))
		}
		if len(b.buf) >= maxStreamBatch {
			return
		}
		select {
		case ev = <-c.Events():
		default:
			return
		}
	}
}

func (s *Server) flush(w http.ResponseWriter, rc *http.ResponseController, b *streamBatch) error {
	if len(b.buf) == 0 {
		return nil
	}
	err := s.send(w, rc, b.buf)
	b.buf = b.buf[:0]
	if cap(b.buf) > maxStreamBatch {
		b.buf = nil
	}
	return err
}

func (s *Server) send(w http.ResponseWriter, rc *http.ResponseController, chunk []byte) error {
	// Wall clock, not s.now: deadlines are enforced by the network stack.
	if err := rc.SetWriteDeadline(time.Now().Add(s.writeWait)); err != nil {
		return err
	}
	if _, err := w.Write(chunk); err != nil {
		return err
	}
	return rc.Flush()
}

// write applies ops and broadcasts the records that changed; the lock keeps broadcasts in seq order.
func (s *Server) write(ctx context.Context, pageID, kind string, a Author, ops []Op) (Result, error) {
	k, ok := s.kinds[kind]
	if !ok {
		return Result{}, ErrNotLive
	}
	if err := s.guard(ctx, pageID, k, a, ops); err != nil {
		return Result{}, err
	}
	if err := s.quota(ctx, pageID, a, ops); err != nil {
		return Result{}, err
	}
	s.beforeCommit(ctx, pageID, k, a, ops)
	res, err := s.lockedCommit(ctx, pageID, a, ops, k, MaxOps)
	if s.reclaim(ctx, pageID, k, ops, err) {
		res, err = s.lockedCommit(ctx, pageID, a, ops, k, MaxOps)
	}
	return res, err
}

func (s *Server) lockedCommit(ctx context.Context, pageID string, a Author, ops []Op, k Kind, maxOps int) (Result, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return s.commit(ctx, pageID, a, ops, k, maxOps)
}

// commit applies and broadcasts one batch under the kind's rules; the caller holds writeMu.
func (s *Server) commit(ctx context.Context, pageID string, a Author, ops []Op, k Kind, maxOps int) (Result, error) {
	if err := s.ownerOnly(ctx, pageID, k, a, ops); err != nil {
		return Result{}, err
	}
	return s.commitAllowed(ctx, pageID, a, ops, k, maxOps)
}

// commitAllowed is commit for a batch whose owner-only ops were checked under the same writeMu.
func (s *Server) commitAllowed(ctx context.Context, pageID string, a Author, ops []Op, k Kind, maxOps int) (Result, error) {
	ops, err := s.settle(ctx, pageID, k, a, ops)
	if err != nil {
		return Result{}, err
	}
	sources, err := s.binds(ctx, pageID, k, a, ops)
	if err := errors.Join(s.protected(ctx, pageID, k, a, ops), err); err != nil {
		return Result{}, err
	}
	if !a.Upkeep {
		s.seedSources(ctx, sources)
	}
	res, err := s.store.apply(ctx, pageID, a, ops, k, maxOps)
	if err != nil {
		return res, err
	}
	return res, s.announce(pageID, k, a, res)
}

// announce broadcasts a stored batch; the caller holds writeMu since before it was stored.
func (s *Server) announce(pageID string, k Kind, a Author, res Result) error {
	if len(res.Applied) == 0 {
		return nil
	}
	type batch struct {
		Seq int64 `json:"seq"`
		By  by    `json:"by"`
		Ops []Op  `json:"ops"`
		Now int64 `json:"now"`
		// OpIDs lets the author's own tab drop its unanswered copy of an op the batch already holds.
		OpIDs []string `json:"op_ids,omitempty"`
		Moves []Move   `json:"moves,omitempty"`
	}
	// Merged records, not the request's ops, so skipped ops never reach clients.
	b := batch{Seq: res.Seq, By: by{a.ID, a.Name, colorFor(a.ID)}, Ops: batchOps(res.Applied), Now: s.now().UnixMilli(), OpIDs: res.OpIDs, Moves: res.Moves}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	// Public viewers still get the seq when every op is private, so their seq tracking stays in step.
	shown, err := s.shownBatch(pageID, k, res)
	if err != nil {
		log.Printf("live %s: streams closed to reload: %v", pageID, err)
		s.hub.CloseAll(pageID)
	}
	b.By, b.Ops, b.OpIDs, b.Moves = by{Name: publicName}, batchOps(k.publicBatch(shown)), nil, nil
	pub, err := json.Marshal(b)
	if err != nil {
		return err
	}
	s.hub.Publish(pageID, Event{Name: "batch", Data: data, Public: pub, Seq: res.Seq})
	if s.onCommit != nil {
		s.onCommit(pageID, k.Name, a, res)
	}
	return nil
}

func batchOps(recs []Record) []Op {
	out := make([]Op, len(recs))
	for i, rec := range recs {
		out[i] = Op{Op: "set", Coll: rec.Coll, ID: rec.ID, Data: rec.Data}
		if rec.Deleted {
			out[i] = Op{Op: "delete", Coll: rec.Coll, ID: rec.ID}
		}
	}
	return out
}

// reclaim frees records after err hit the record cap, as one batch by no user; true when the caller should
// retry once. It computes outside writeMu and commits only if the page is still at the snapshot's seq;
// a page with nothing to free is not rescanned until its seq changes.
func (s *Server) reclaim(ctx context.Context, pageID string, k Kind, batch []Op, err error) bool {
	if k.Reclaim == nil || !errors.As(err, new(recordCapError)) {
		return false
	}
	// Check the memo before the costly snapshot read.
	if cur, err := s.store.Seq(ctx, pageID); err == nil {
		s.reclaimMu.Lock()
		none := s.reclaimNone[pageID] == cur
		s.reclaimMu.Unlock()
		if none {
			return false
		}
	}
	seq, recs, err := s.store.Snapshot(ctx, pageID)
	if err != nil {
		log.Printf("live reclaim %s: %v", pageID, err)
		return false
	}
	s.reclaimMu.Lock()
	none := s.reclaimNone[pageID] == seq
	s.reclaimMu.Unlock()
	if none {
		return false
	}
	free := k.Reclaim(recs, batch)
	if len(free) == 0 {
		s.reclaimMu.Lock()
		if len(s.reclaimNone) > 1000 {
			clear(s.reclaimNone)
		}
		s.reclaimNone[pageID] = seq
		s.reclaimMu.Unlock()
		return false
	}
	_, ok, err := s.commitIfSeq(ctx, pageID, seq, Author{Upkeep: true}, free, k, len(free))
	if err != nil {
		log.Printf("live reclaim %s: %v", pageID, err)
	}
	return ok && err == nil
}

func (s *Server) allow(k rateKey, perSecond int) bool {
	s.rateMu.Lock()
	defer s.rateMu.Unlock()
	now := s.now()
	if len(s.rate) > 1000 {
		for k, w := range s.rate {
			if now.Sub(w.start) >= time.Second {
				delete(s.rate, k)
			}
		}
	}
	if s.rate[k] == nil {
		s.rate[k] = &window{}
	}
	return s.rate[k].allow(now, perSecond)
}

// writer resolves a live-token POST to an editor, writing the refusal when it is not one.
func (s *Server) writer(w http.ResponseWriter, r *http.Request, rawTok string) (content.LiveToken, access, bool) {
	lt, err := content.VerifyLive(s.key, rawTok, s.now())
	if err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": statusText[http.StatusForbidden]})
		return lt, access{}, false
	}
	a, status := s.authorizeTitled(r.Context(), lt.PageID, lt.UserID, false, 0)
	if status != 0 {
		writeJSON(w, status, map[string]string{"error": statusText[status]})
		return lt, access{}, false
	}
	return lt, a, true
}

// decodeBody reads a size-capped JSON body, writing 413 or 400 on failure.
func decodeBody(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v)
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "dữ liệu quá lớn"})
	case err != nil:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "dữ liệu không hợp lệ"})
	default:
		return true
	}
	return false
}

func (s *Server) ops(w http.ResponseWriter, r *http.Request, rawTok string) {
	lt, may, ok := s.writer(w, r, rawTok)
	if !ok {
		return
	}
	kind, canEdit := may.kind, may.canEdit
	if !canEdit && (!s.kinds[kind].ViewerWrites || s.viewOnly(r.Context(), lt.PageID, lt.UserID)) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": s.say(r, lt.UserID, "bạn chỉ có quyền xem")})
		return
	}
	if !s.allow(rateKey{lt.UserID, lt.PageID, false}, batchesPerSecond) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, lt.UserID, "thao tác quá nhanh, hãy thử lại")})
		return
	}
	var body struct {
		Ops           []Op   `json:"ops"`
		ClientBatchID string `json:"client_batch_id"`
	}
	if !decodeBody(w, r, maxBody, &body) {
		return
	}
	if !lt.Shell {
		body.Ops = withoutMerge(body.Ops)
	}
	a, err := s.author(r.Context(), lt.UserID)
	if err != nil {
		log.Printf("live user %d: %v", lt.UserID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	a.ViewOnly, a.Scripted = !canEdit, !lt.Shell
	res, err := s.write(r.Context(), lt.PageID, kind, a, body.Ops)
	var refused *RefusedError
	var conflict *ConflictError
	switch {
	case errors.As(err, &refused):
		s.sayRefused(w, r, lt.UserID, refused)
	case errors.As(err, &conflict):
		writeJSON(w, http.StatusConflict, map[string]any{"error": s.say(r, lt.UserID, ErrConflict.Error()), "refused": []string{conflict.ID}, "conflict": true})
	case errors.Is(err, ErrLimit):
		writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": s.say(r, lt.UserID, err.Error())})
	case errors.Is(err, ErrNotLive):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": statusText[http.StatusNotFound]})
	case err != nil:
		log.Printf("live write %s: %v", lt.PageID, err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
	default:
		out := map[string]any{"seq": res.Seq, "skipped": res.Skipped}
		if len(res.Repeated) > 0 {
			out["repeated"] = res.Repeated
		}
		if len(res.SkippedOps) > 0 {
			out["skipped_ops"] = res.SkippedOps
		}
		if len(res.Unfollowed) > 0 {
			out["unfollowed"] = res.Unfollowed
		}
		writeJSON(w, http.StatusOK, out)
	}
}

func (s *Server) sayRefused(w http.ResponseWriter, r *http.Request, uid int64, e *RefusedError) {
	out := map[string]any{"error": s.say(r, uid, e.Reason), "refused": append([]string{}, e.IDs...)}
	if e.Locked {
		out["locked"] = true
	}
	writeJSON(w, http.StatusConflict, out)
}

type cursor struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

func (s *Server) presence(w http.ResponseWriter, r *http.Request, rawTok string) {
	lt, may, ok := s.writer(w, r, rawTok)
	if !ok {
		return
	}
	canEdit := may.canEdit && !may.locked
	var body struct {
		Client    string    `json:"client"`
		Cursor    *cursor   `json:"cursor"`
		Selection []string  `json:"selection"`
		Laser     []cursor  `json:"laser"`
		View      *viewport `json:"view"`
	}
	if !decodeBody(w, r, maxPresenceBody, &body) {
		return
	}
	c := s.hub.client(lt.PageID, body.Client)
	switch {
	case c == nil || c.Author.ID != lt.UserID:
		writeJSON(w, http.StatusNotFound, map[string]string{"error": s.say(r, lt.UserID, "kết nối đã đóng")})
		return
	case !s.allow(rateKey{lt.UserID, lt.PageID, true}, presencePerSecond):
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": s.say(r, lt.UserID, "thao tác quá nhanh, hãy thử lại")})
		return
	case !canEdit && len(body.Laser) == 0 && body.View == nil:
		w.WriteHeader(http.StatusNoContent)
		return
	case !canEdit:
		body.Cursor, body.Selection = nil, nil
	}
	for _, id := range body.Selection {
		if !idRe.MatchString(id) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": s.say(r, lt.UserID, "mã phần tử không hợp lệ")})
			return
		}
	}
	if len(body.Laser) > maxLaserPoints {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": s.say(r, lt.UserID, fmt.Sprintf("laser tối đa %d điểm", maxLaserPoints))})
		return
	}
	if err := body.View.valid(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": s.say(r, lt.UserID, err.Error())})
		return
	}
	if body.Selection == nil {
		body.Selection = []string{}
	}
	type presence struct {
		Client    string    `json:"client"`
		By        by        `json:"by"`
		Cursor    *cursor   `json:"cursor"`
		Selection []string  `json:"selection"`
		Laser     []cursor  `json:"laser,omitempty"`
		View      *viewport `json:"view,omitempty"`
	}
	p := presence{c.ID, by{c.Author.ID, c.Author.Name, colorFor(c.Author.ID)}, body.Cursor, body.Selection, body.Laser, body.View}
	data, err1 := json.Marshal(p)
	p.By = by{Name: publicName, Color: colorForClient(c.ID)}
	pub, err2 := json.Marshal(p)
	if err := errors.Join(err1, err2); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": statusText[http.StatusInternalServerError]})
		return
	}
	s.hub.Publish(lt.PageID, Event{Name: "presence", Data: data, Public: pub, Skip: c})
	w.WriteHeader(http.StatusNoContent)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
