package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

const (
	StateRunning  = "running"
	StateDone     = "done"
	StateFailed   = "failed"
	StateCanceled = "canceled"

	jobTimeout  = 15 * time.Minute
	maxSkipped  = 500
	globalSlots = 2
)

var (
	ErrBusy       = errors.New("bạn đang có một lượt nhập chưa xong")
	ErrServerBusy = errors.New("máy chủ đang bận nhập tệp, hãy thử lại sau ít phút")
	ErrNoJob      = errors.New("chưa có lượt nhập nào")
)

// Message maps a Start, Status or Cancel error to an HTTP status and a message safe to show.
func Message(err error) (int, string) {
	switch {
	case errors.Is(err, ErrTooLarge):
		return http.StatusRequestEntityTooLarge, ErrTooLarge.Error()
	case errors.Is(err, ErrFormat), errors.Is(err, ErrUnsafe):
		return http.StatusBadRequest, err.Error()
	case errors.Is(err, ErrBusy):
		return http.StatusConflict, ErrBusy.Error()
	case errors.Is(err, ErrServerBusy):
		return http.StatusServiceUnavailable, ErrServerBusy.Error()
	case errors.Is(err, ErrNoJob):
		return http.StatusNotFound, ErrNoJob.Error()
	}
	return http.StatusInternalServerError, "nhập tệp thất bại"
}

type Created struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Kind  string `json:"kind"`
	URL   string `json:"url"`
}

// Status is one user's latest import as the user sees it.
type Status struct {
	State   string    `json:"state"`
	File    string    `json:"file"`
	Format  string    `json:"format"`
	Done    int       `json:"done"`
	Total   int       `json:"total"`
	Created []Created `json:"created"`
	Skipped []Skipped `json:"skipped"`
	Error   string    `json:"error,omitempty"`
}

// In returns the status with its messages in lang; file names stay as uploaded.
func (st Status) In(lang string) Status {
	st.Error = i18n.LocalizeText(st.Error, lang)
	skipped := make([]Skipped, len(st.Skipped))
	for i, k := range st.Skipped {
		skipped[i] = Skipped{k.Name, i18n.LocalizeText(k.Reason, lang)}
	}
	st.Skipped = skipped
	return st
}

type Deps struct {
	Pages     *pages.Service
	Live      *live.Server
	AppOrigin string
	Limits    Limits
}

type job struct {
	st     Status
	cancel context.CancelFunc
	done   chan struct{}
}

// Service runs at most one import per user and a few across the server, each in the background.
type Service struct {
	d       Deps
	mu      sync.Mutex
	jobs    map[int64]*job
	slots   chan struct{}
	gate    chan struct{}
	created func()
}

func New(d Deps) *Service {
	if d.Limits == (Limits{}) {
		d.Limits = DefaultLimits
	}
	return &Service{d: d, jobs: map[int64]*job{}, slots: make(chan struct{}, globalSlots)}
}

// MaxUpload is the largest file Start accepts.
func (s *Service) MaxUpload() int64 { return s.d.Limits.Upload }

func snapshot(j *job) Status {
	st := j.st
	st.Created = append([]Created{}, st.Created...)
	st.Skipped = append([]Skipped{}, st.Skipped...)
	return st
}

// Start checks the file and begins importing it as u; pages are owned by u.
func (s *Service) Start(u auth.User, file string, data []byte) (Status, error) {
	return s.StartAs(u, file, data, "")
}

// StartAs is Start with a target kind for the file: "" detects it, "db" turns a single .csv into a database.
func (s *Service) StartAs(u auth.User, file string, data []byte, as string) (Status, error) {
	p, err := detect(file, data, s.d.Limits)
	if err != nil {
		return Status{}, err
	}
	switch {
	case as == "db" && len(p.items) == 1 && p.items[0].format == "csv":
		p.items[0].format = "csvdb"
	case as != "":
		return Status{}, ErrFormat
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if j := s.jobs[u.ID]; j != nil && j.st.State == StateRunning {
		return Status{}, ErrBusy
	}
	select {
	case s.slots <- struct{}{}:
	default:
		return Status{}, ErrServerBusy
	}
	ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	j := &job{st: Status{State: StateRunning, File: truncate(file, 200), Format: p.format, Total: len(p.items), Skipped: p.skipped},
		cancel: cancel, done: make(chan struct{})}
	s.jobs[u.ID] = j
	go s.run(ctx, u, j, p, s.gate)
	return snapshot(j), nil
}

func (s *Service) Status(userID int64) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[userID]
	if j == nil {
		return Status{}, ErrNoJob
	}
	return snapshot(j), nil
}

// Cancel stops the user's running import; pages already created stay.
func (s *Service) Cancel(userID int64) (Status, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	j := s.jobs[userID]
	if j == nil {
		return Status{}, ErrNoJob
	}
	j.cancel()
	return snapshot(j), nil
}

// Wait blocks until the user's import ends or ctx is done.
func (s *Service) Wait(ctx context.Context, userID int64) (Status, error) {
	s.mu.Lock()
	j := s.jobs[userID]
	s.mu.Unlock()
	if j == nil {
		return Status{}, ErrNoJob
	}
	select {
	case <-j.done:
	case <-ctx.Done():
	}
	return s.Status(userID)
}

func (s *Service) update(j *job, fn func(st *Status)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&j.st)
}

func (s *Service) skip(j *job, items ...Skipped) {
	s.update(j, func(st *Status) {
		for _, it := range items {
			if len(st.Skipped) < maxSkipped {
				st.Skipped = append(st.Skipped, it)
			}
		}
	})
}

const relinkTimeout = 2 * time.Minute

func (s *Service) run(ctx context.Context, u auth.User, j *job, p *plan, gate chan struct{}) {
	defer func() {
		j.cancel()
		<-s.slots
		close(j.done)
	}()
	if gate != nil {
		<-gate
	}
	r := &runner{s: s, u: u, j: j, p: p, ids: map[string]string{}, folders: map[string]int64{}, planned: map[string]bool{}}
	for _, it := range p.items {
		r.planned[it.path] = true
	}
	err := r.safeAll(ctx)
	s.update(j, func(st *Status) {
		switch {
		case ctx.Err() != nil && !errors.Is(ctx.Err(), context.DeadlineExceeded):
			st.State = StateCanceled
		case err != nil:
			st.State = StateFailed
			st.Error = reason(err)
		case ctx.Err() != nil:
			st.State, st.Error = StateFailed, "nhập tệp quá lâu nên đã dừng"
		default:
			st.State = StateDone
		}
	})
}

type runner struct {
	s       *Service
	u       auth.User
	j       *job
	p       *plan
	ids     map[string]string
	planned map[string]bool
	folders map[string]int64
	relink  []string
	made    int
}

func reason(err error) string {
	for _, known := range []error{ErrBomb, ErrUnsafe, ErrFormat, errFileTooLarge, errMissing, errCorrupt, errXMLLimit, errBadXML} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	if errors.Is(err, pages.ErrInvalid) {
		return strings.TrimPrefix(err.Error(), pages.ErrInvalid.Error()+": ")
	}
	if strings.HasPrefix(err.Error(), "CSV") || strings.HasPrefix(err.Error(), "không") {
		return err.Error()
	}
	log.Printf("import: %v", err)
	return "không đọc được tệp"
}

func (r *runner) safeAll(ctx context.Context) (err error) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("import: panic: %v", p)
			err = errPanic
		}
	}()
	return r.all(ctx)
}

var errPanic = errors.New("không đọc được tệp")

func (r *runner) all(ctx context.Context) error {
	if err := r.pages(ctx); err != nil {
		return err
	}
	relinkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), relinkTimeout)
	defer cancel()
	for _, id := range r.relink {
		if err := r.fixLinks(relinkCtx, id); err != nil {
			log.Printf("import relink %s: %v", id, err)
			r.s.skip(r.j, Skipped{id, "không cập nhật được liên kết giữa các trang"})
		}
	}
	return nil
}

func (r *runner) pages(ctx context.Context) error {
	for _, it := range r.p.items {
		if ctx.Err() != nil {
			return nil
		}
		outs, err := convert(r.p.a, it, r.s.d.Limits)
		if errors.Is(err, ErrBomb) {
			return err
		}
		if err != nil {
			r.s.skip(r.j, Skipped{it.path, reason(err)})
		}
		for i, o := range outs {
			id, err := r.create(ctx, it, o)
			if err != nil {
				r.s.skip(r.j, Skipped{it.path, reason(err)})
				continue
			}
			if i == 0 {
				r.ids[it.path] = id
			}
			if r.s.created != nil {
				r.s.created()
			}
		}
		r.s.update(r.j, func(st *Status) { st.Done++ })
	}
	return nil
}

func (r *runner) url(id string) string { return strings.TrimRight(r.s.d.AppOrigin, "/") + "/a/" + id }

func (r *runner) lookup(final bool) func(string) (string, bool) {
	return func(p string) (string, bool) {
		if id, ok := r.ids[p]; ok {
			return r.url(id), false
		}
		return "", !final && r.planned[p]
	}
}

func (r *runner) create(ctx context.Context, it item, o output) (string, error) {
	if r.made >= r.s.d.Limits.Pages {
		return "", fmt.Errorf("%w: tối đa %d trang mỗi lượt nhập", pages.ErrInvalid, r.s.d.Limits.Pages)
	}
	r.s.skip(r.j, o.skipped...)
	pending := false
	var err error
	if o.kind == doc.Kind.Name {
		var dropped []Skipped
		o.blocks, pending = resolveLinks(o.blocks, r.lookup(false))
		if o.seed, dropped, err = docSeed(it.path, o.blocks, r.maxSeed(doc.Kind)); err != nil {
			return "", err
		}
		r.s.skip(r.j, dropped...)
	}
	ops, err := checkSeed(kindOf(o.kind), o.seed)
	if err != nil {
		return "", err
	}
	if o.tab != "" && !hasTab(ops, o.tab) {
		return "", fmt.Errorf("%w: bảng tính không hợp lệ", pages.ErrInvalid)
	}
	p, err := r.s.d.Pages.Create(ctx, r.u, o.title, templates.Shell(o.kind, o.title, o.seed))
	if err != nil {
		return "", err
	}
	if folder := r.folder(ctx, it.path); folder != 0 {
		if err := r.s.d.Pages.MoveToFolder(ctx, r.u, p.ID, folder); err != nil {
			log.Printf("import move %s: %v", p.ID, err)
		}
	}
	r.made++
	if pending {
		r.relink = append(r.relink, p.ID)
	}
	r.s.update(r.j, func(st *Status) {
		st.Created = append(st.Created, Created{ID: p.ID, Title: p.Title, Kind: o.kind, URL: r.url(p.ID)})
	})
	return p.ID, nil
}

func kindOf(name string) live.Kind {
	switch name {
	case doc.Kind.Name:
		return doc.Kind
	case sheet.Kind.Name:
		return sheet.Kind
	case livedb.Kind.Name:
		return livedb.Kind
	}
	return live.Board
}

func (r *runner) maxSeed(k live.Kind) int {
	return min(int(r.s.d.Pages.Limits().MaxFileBytes), k.MaxBytes) - 1024
}

func (r *runner) folder(ctx context.Context, name string) int64 {
	segs := folderOf(name)
	if r.p.format == "Word" || len(segs) == 0 {
		return 0
	}
	top := truncate(segs[0], 60)
	id, err := r.ensureFolder(ctx, top, 0)
	if err != nil || len(segs) == 1 {
		return id
	}
	sub, err := r.ensureFolder(ctx, truncate(strings.Join(segs[1:], " / "), 60), id)
	if err != nil {
		return id
	}
	return sub
}

func (r *runner) ensureFolder(ctx context.Context, name string, parent int64) (int64, error) {
	key := fmt.Sprint(parent, "/", name)
	if id, ok := r.folders[key]; ok {
		if id < 0 {
			return 0, errors.New("folder failed")
		}
		return id, nil
	}
	f, err := r.s.d.Pages.CreateFolder(ctx, r.u, name, parent)
	if err != nil {
		r.folders[key] = -1
		r.s.skip(r.j, Skipped{name, "không tạo được thư mục: " + reason(err)})
		return 0, err
	}
	r.folders[key] = f.ID
	return f.ID, nil
}

func (r *runner) fixLinks(ctx context.Context, pageID string) error {
	look := r.lookup(true)
	_, err := r.s.d.Live.Update(ctx, r.u.ID, pageID, doc.Kind.Name, doc.MaxRecords, func(_ int64, recs []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for _, b := range doc.Load(recs).Blocks() {
			fixed, _ := resolveLinks([]doc.Block{b}, look)
			if blockEqual(fixed[0], b) {
				continue
			}
			data, err := doc.Marshal(fixed[0])
			if err != nil {
				return nil, err
			}
			ops = append(ops, live.Op{Op: "set", Coll: "blocks", ID: b.ID, Data: data})
		}
		return ops, nil
	})
	return err
}

func blockEqual(a, b doc.Block) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}
