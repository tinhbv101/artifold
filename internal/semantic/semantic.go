// Package semantic keeps each member's opt-in meaning-based index of the pages they can view, built and queried with their own AI key.
package semantic

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"log"
	"math"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"teampages/internal/ai"
	"teampages/internal/search"
)

const (
	// MaxChunks caps one member's index.
	MaxChunks = 50000
	// DailyChunks caps how many chunks one member's key embeds per UTC day.
	DailyChunks = 20000
	// RefreshDelay is how long a changed page waits before its indexed copies are refreshed, so edit bursts embed once.
	RefreshDelay = 30 * time.Second

	chunkRunes    = 800
	maxPageChunks = 256
	idlePoll      = time.Minute
)

// ErrOff means the member has not turned on meaning-based search.
var ErrOff = errors.New("semantic search is off")

// AI is what the index needs from the assistant: embeddings and chat with the member's own key.
type AI interface {
	Embed(ctx context.Context, uid int64, provider, model string, texts []string) ([][]float32, error)
	Begin(uid int64) (done func(), err error)
	Chat(ctx context.Context, uid int64, req ai.Request, emit func(string) error) error
}

// Access reports whether uid may view the untrashed page now.
type Access func(ctx context.Context, uid int64, pageID string) (bool, error)

type Service struct {
	db        *sql.DB
	ai        AI
	access    Access
	render    search.Render
	now       func() time.Time
	maxChunks int
	daily     int
	mu        sync.Mutex
	changed   map[string]time.Time
	wake      chan struct{}
	locate    func(ctx context.Context, pageID, excerpt string) (string, bool)
}

// LocateBlocks sets how a citation finds the doc block an excerpt came from; call it before serving.
func (s *Service) LocateBlocks(fn func(ctx context.Context, pageID, excerpt string) (blockID string, ok bool)) {
	s.locate = fn
}

func New(db *sql.DB, a AI, access Access, render search.Render, now func() time.Time) *Service {
	return &Service{db: db, ai: a, access: access, render: render, now: now, maxChunks: MaxChunks, daily: DailyChunks,
		changed: map[string]time.Time{}, wake: make(chan struct{}, 1)}
}

func inputErr(msg string) error { return &ai.Error{Kind: ai.KindInput, Detail: msg} }

type Status struct {
	On                     bool
	Provider, Model        string
	Paused, Capped         bool
	WaitUntil              time.Time
	Error                  string
	Pages, Pending, Chunks int
}

func (s *Service) Status(ctx context.Context, uid int64) (Status, error) {
	var st Status
	var wait int64
	err := s.db.QueryRowContext(ctx, `SELECT provider, model, paused, capped, wait_until, error FROM semantic_settings WHERE user_id = ?`, uid).
		Scan(&st.Provider, &st.Model, &st.Paused, &st.Capped, &wait, &st.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return Status{}, nil
	}
	if err != nil {
		return Status{}, err
	}
	st.On = true
	if wait > s.now().Unix() {
		st.WaitUntil = time.Unix(wait, 0)
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(dirty > 0), 0), (SELECT count(*) FROM semantic_chunks WHERE user_id = ?)
		FROM semantic_pages WHERE user_id = ?`, uid, uid).Scan(&st.Pages, &st.Pending, &st.Chunks)
	return st, err
}

// Enable turns the index on with provider's embedding model (its default when model is empty) and queues every page uid can view; a new provider or model starts over.
func (s *Service) Enable(ctx context.Context, uid int64, provider, model string) error {
	def, _, ok := ai.EmbedDefault(provider)
	if !ok {
		return inputErr("Nhà cung cấp này không có API nhúng văn bản, hãy chọn OpenAI, Gemini, OpenRouter hoặc máy chủ tương thích OpenAI.")
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = def
	}
	if model == "" || len(model) > 100 || strings.ContainsFunc(model, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return inputErr("Hãy nhập tên mô hình nhúng (tối đa 100 ký tự, không có khoảng trắng).")
	}
	var hasKey bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM ai_keys WHERE user_id = ? AND provider = ?)`, uid, provider).Scan(&hasKey); err != nil {
		return err
	}
	if !hasKey {
		return &ai.Error{Kind: ai.KindNoKey}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM semantic_settings WHERE user_id = ? AND (provider <> ? OR model <> ?)`, uid, provider, model); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO semantic_settings(user_id, provider, model, created_at) VALUES (?, ?, ?, ?)
		ON CONFLICT(user_id) DO UPDATE SET paused = 0, capped = 0, error = ''`, uid, provider, model, s.now().Unix()); err != nil {
		return err
	}
	if err := queueVisible(ctx, tx, uid); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.poke()
	return nil
}

func queueVisible(ctx context.Context, tx *sql.Tx, uid int64) error {
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO semantic_pages(user_id, page_id, dirty)
		SELECT ?, p.id, 1 FROM pages p WHERE p.deleted_at IS NULL
		AND EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = p.id AND a.user_id = ?)`, uid, uid)
	return err
}

// Disable opts uid out and deletes their whole index.
func (s *Service) Disable(ctx context.Context, uid int64) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM semantic_settings WHERE user_id = ?`, uid)
	return err
}

func (s *Service) SetPaused(ctx context.Context, uid int64, paused bool) error {
	_, err := s.db.ExecContext(ctx, `UPDATE semantic_settings SET paused = ?, error = CASE WHEN ? THEN error ELSE '' END WHERE user_id = ?`, paused, paused, uid)
	s.poke()
	return err
}

// Cancel stops the build: pages never indexed leave the queue and indexed ones keep their current chunks.
func (s *Service) Cancel(ctx context.Context, uid int64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM semantic_pages WHERE user_id = ? AND dirty > 0
		AND NOT EXISTS (SELECT 1 FROM semantic_chunks c WHERE c.user_id = semantic_pages.user_id AND c.page_id = semantic_pages.page_id)`, uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE semantic_pages SET dirty = 0 WHERE user_id = ?`, uid); err != nil {
		return err
	}
	return tx.Commit()
}

// Changed marks a page for refresh in every index that holds it; it only touches memory, so it is safe under a writer's lock.
func (s *Service) Changed(pageID string) {
	s.mu.Lock()
	if _, ok := s.changed[pageID]; !ok {
		s.changed[pageID] = s.now()
	}
	s.mu.Unlock()
	s.poke()
}

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run builds and refreshes indexes, one page at a time, until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if s.safeStep(ctx) {
			continue
		}
		t := time.NewTimer(idlePoll)
		select {
		case <-ctx.Done():
		case <-s.wake:
		case <-t.C:
		}
		t.Stop()
	}
}

func (s *Service) safeStep(ctx context.Context) (worked bool) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("semantic: panic: %v", r)
			worked = false
		}
	}()
	return s.step(ctx)
}

func (s *Service) flushChanged(ctx context.Context) {
	cutoff := s.now().Add(-RefreshDelay)
	var due []string
	s.mu.Lock()
	for id, at := range s.changed {
		if !at.After(cutoff) {
			due = append(due, id)
			delete(s.changed, id)
		}
	}
	s.mu.Unlock()
	for _, id := range due {
		if _, err := s.db.ExecContext(ctx, `UPDATE semantic_pages SET dirty = dirty + 1 WHERE page_id = ?`, id); err != nil {
			log.Printf("semantic: mark %s: %v", id, err)
		}
	}
}

type job struct {
	uid             int64
	page            string
	dirty           int
	provider, model string
	budgetDay       string
	budgetUsed      int
}

// step does one page of work and reports whether there was any.
func (s *Service) step(ctx context.Context) bool {
	s.flushChanged(ctx)
	var j job
	err := s.db.QueryRowContext(ctx, `SELECT sp.user_id, sp.page_id, sp.dirty, st.provider, st.model, st.budget_day, st.budget_used
		FROM semantic_pages sp JOIN semantic_settings st ON st.user_id = sp.user_id
		WHERE sp.dirty > 0 AND st.paused = 0 AND st.capped = 0 AND st.wait_until <= ? ORDER BY sp.rowid LIMIT 1`, s.now().Unix()).
		Scan(&j.uid, &j.page, &j.dirty, &j.provider, &j.model, &j.budgetDay, &j.budgetUsed)
	if errors.Is(err, sql.ErrNoRows) {
		return false
	}
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("semantic: next job: %v", err)
		}
		return false
	}
	if err := s.index(ctx, j); err != nil && ctx.Err() == nil {
		log.Printf("semantic: index %s for %d: %v", j.page, j.uid, err)
		s.db.ExecContext(ctx, `UPDATE semantic_settings SET wait_until = ? WHERE user_id = ?`, s.now().Add(10*time.Minute).Unix(), j.uid)
	}
	return true
}

func (s *Service) dropPage(ctx context.Context, uid int64, page string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM semantic_pages WHERE user_id = ? AND page_id = ?`, uid, page)
	return err
}

type stored struct {
	vec  []byte
	dims int
}

func (s *Service) index(ctx context.Context, j job) error {
	ok, err := s.access(ctx, j.uid, j.page)
	if err != nil {
		return err
	}
	if !ok {
		return s.dropPage(ctx, j.uid, j.page)
	}
	title, body, found, err := s.render(ctx, j.page)
	if err != nil {
		log.Printf("semantic: render %s: %v; dropped from %d's index", j.page, err, j.uid)
		return s.dropPage(ctx, j.uid, j.page)
	}
	if !found {
		return s.dropPage(ctx, j.uid, j.page)
	}
	chunks := Split(pageText(title, body))
	have := map[string]stored{}
	rows, err := s.db.QueryContext(ctx, `SELECT hash, vec, dims FROM semantic_chunks WHERE user_id = ? AND page_id = ? AND model = ?`, j.uid, j.page, j.model)
	if err != nil {
		return err
	}
	for rows.Next() {
		var h string
		var st stored
		if err := rows.Scan(&h, &st.vec, &st.dims); err != nil {
			rows.Close()
			return err
		}
		have[h] = st
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	var others int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM semantic_chunks WHERE user_id = ? AND page_id <> ?`, j.uid, j.page).Scan(&others); err != nil {
		return err
	}
	if others+len(chunks) > s.maxChunks {
		_, err := s.db.ExecContext(ctx, `UPDATE semantic_settings SET capped = 1 WHERE user_id = ?`, j.uid)
		return err
	}
	var need []string
	var needAt []int
	for i, c := range chunks {
		if _, ok := have[c.Hash]; !ok {
			need, needAt = append(need, c.Text), append(needAt, i)
		}
	}
	now := s.now()
	today := now.UTC().Format(time.DateOnly)
	used := j.budgetUsed
	if j.budgetDay != today {
		used = 0
	}
	if used+len(need) > s.daily {
		y, m, d := now.UTC().Date()
		_, err := s.db.ExecContext(ctx, `UPDATE semantic_settings SET wait_until = ? WHERE user_id = ?`, time.Date(y, m, d+1, 0, 0, 0, 0, time.UTC).Unix(), j.uid)
		return err
	}
	vecs := make([]stored, len(chunks))
	for i, c := range chunks {
		vecs[i] = have[c.Hash]
	}
	if len(need) > 0 {
		out, err := s.ai.Embed(ctx, j.uid, j.provider, j.model, need)
		if err != nil {
			return s.embedFailed(ctx, j, err)
		}
		for k, v := range out {
			vecs[needAt[k]] = stored{encode(normalize(v)), len(v)}
		}
	}
	return s.save(ctx, j, chunks, vecs, today, used+len(need))
}

func (s *Service) save(ctx context.Context, j job, chunks []Chunk, vecs []stored, today string, used int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var same bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM semantic_settings st JOIN semantic_pages sp ON sp.user_id = st.user_id
		WHERE st.user_id = ? AND st.provider = ? AND st.model = ? AND sp.page_id = ?)`, j.uid, j.provider, j.model, j.page).Scan(&same); err != nil || !same {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM semantic_chunks WHERE user_id = ? AND page_id = ?`, j.uid, j.page); err != nil {
		return err
	}
	now := s.now().Unix()
	for i, c := range chunks {
		if _, err := tx.ExecContext(ctx, `INSERT INTO semantic_chunks(user_id, page_id, ord, start, hash, vec, model, dims, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, j.uid, j.page, i, c.Start, c.Hash, vecs[i].vec, j.model, vecs[i].dims, now); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE semantic_settings SET budget_day = ?, budget_used = ?, error = '' WHERE user_id = ?`, today, used, j.uid); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE semantic_pages SET dirty = 0 WHERE user_id = ? AND page_id = ? AND dirty = ?`, j.uid, j.page, j.dirty); err != nil {
		return err
	}
	return tx.Commit()
}

// embedFailed parks the build: a bad key or model pauses it until the member acts, a page the provider rejects leaves the index, a quota or outage retries later.
func (s *Service) embedFailed(ctx context.Context, j job, err error) error {
	uid, msg := j.uid, ai.UserMessage(err)
	var e *ai.Error
	if errors.As(err, &e) && e.Kind == ai.KindUpstream && e.Status >= 400 && e.Status < 500 {
		log.Printf("semantic: provider rejected %s (%d); dropped from %d's index", j.page, e.Status, uid)
		return s.dropPage(ctx, uid, j.page)
	}
	if errors.As(err, &e) && (e.Kind == ai.KindKey || e.Kind == ai.KindModel || e.Kind == ai.KindNoKey || e.Kind == ai.KindBlocked || e.Kind == ai.KindInput) {
		_, err := s.db.ExecContext(ctx, `UPDATE semantic_settings SET paused = 1, error = ? WHERE user_id = ?`, msg, uid)
		return err
	}
	wait := 10 * time.Minute
	if errors.As(err, &e) && (e.Kind == ai.KindQuota || e.Kind == ai.KindRate) {
		wait = time.Hour
	}
	_, uerr := s.db.ExecContext(ctx, `UPDATE semantic_settings SET wait_until = ?, error = ? WHERE user_id = ?`, s.now().Add(wait).Unix(), msg, uid)
	return uerr
}

func pageText(title, body string) string { return strings.TrimSpace(title + "\n\n" + body) }

// Chunk is one piece of a page's text; Start is its byte offset and Hash identifies its text.
type Chunk struct {
	Start int
	Text  string
	Hash  string
}

// Split cuts text into chunks of at most chunkRunes runes, preferring line then word breaks, and at most maxPageChunks of them.
func Split(text string) []Chunk {
	var out []Chunk
	pos := 0
	for pos < len(text) && len(out) < maxPageChunks {
		end, n, brk, space := pos, 0, -1, -1
		for end < len(text) && n < chunkRunes {
			r, w := utf8.DecodeRuneInString(text[end:])
			end += w
			n++
			if n > chunkRunes/2 {
				if r == '\n' {
					brk = end
				} else if unicode.IsSpace(r) {
					space = end
				}
			}
		}
		if end < len(text) {
			if brk > 0 {
				end = brk
			} else if space > 0 {
				end = space
			}
		}
		piece := text[pos:end]
		lead := len(piece) - len(strings.TrimLeftFunc(piece, unicode.IsSpace))
		if t := strings.TrimSpace(piece); t != "" {
			sum := sha256.Sum256([]byte(t))
			out = append(out, Chunk{Start: pos + lead, Text: t, Hash: hex.EncodeToString(sum[:16])})
		}
		pos = end
	}
	return out
}

func normalize(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	out := make([]float32, len(v))
	if sum == 0 {
		return out
	}
	n := math.Sqrt(sum)
	for i, x := range v {
		out[i] = float32(float64(x) / n)
	}
	return out
}

func encode(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, x := range v {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(x))
	}
	return b
}

func dot(q []float32, b []byte) float32 {
	var sum float32
	for i := range q {
		sum += q[i] * math.Float32frombits(binary.LittleEndian.Uint32(b[4*i:]))
	}
	return sum
}
