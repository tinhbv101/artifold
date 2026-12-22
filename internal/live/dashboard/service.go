package dashboard

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"

	"teampages/internal/live"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

// RefreshEvery is the shortest gap between two refresh signals to one dashboard's viewers.
const RefreshEvery = 2 * time.Second

// Out is what _live/computed returns. Hidden means a public viewer gets titles only because the owner has not
// turned on public data.
type Out struct {
	Public bool              `json:"public"`
	Hidden bool              `json:"hidden,omitempty"`
	Cards  map[string]Result `json:"cards"`
}

// Service computes dashboards and tells their viewers to refetch when a source page changes.
type Service struct {
	srv     *live.Server
	publish func(pageID string)
	names   func(ctx context.Context, id int64) (string, error)
	every   time.Duration

	mu      sync.Mutex
	watched map[string]map[string]bool
	bound   map[string][]string
	held    map[string]bool
	dirty   map[string]bool
	shared  map[sourceKey]*Data
}

const maxShared = 8

type sourceKey struct {
	page, kind string
	seq        int64
}

// NewService wires computing to srv; publish sends a refresh signal to a dashboard's open streams, names gives a
// member's display name for person columns (nil: ids).
func NewService(srv *live.Server, publish func(pageID string), names func(ctx context.Context, id int64) (string, error)) *Service {
	return &Service{srv: srv, publish: publish, names: names, every: RefreshEvery,
		watched: map[string]map[string]bool{}, bound: map[string][]string{}, held: map[string]bool{}, dirty: map[string]bool{}, shared: map[sourceKey]*Data{}}
}

// Compute is the live.ComputeFunc for dashboards: members read every source with their own access; public links
// and thumbnails read with the owner's access only when the owner turned public data on. A card shows data only while
// the member who last bound it can view its source too.
func (s *Service) Compute(ctx context.Context, pageID, kind string, uid int64, public bool) (any, error) {
	if kind != Kind.Name {
		return nil, &live.NotLiveError{Kind: kind}
	}
	v, err := s.srv.View(ctx, uid, pageID, Kind.Name)
	if err != nil {
		return nil, err
	}
	d := Load(v.Records)
	s.watch(pageID, d)
	out := Out{Public: d.Public, Cards: map[string]Result{}}
	if public && !d.Public {
		out.Hidden = true
		return out, nil
	}
	release, err := sheet.AcquireRead(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	out.Cards = Compute(ctx, memberReader(ctx, s.srv, uid, s.source), d, s.nameOf(ctx))
	if public {
		for id, r := range out.Cards {
			r.Title, r.Meta, r.Rebind, r.Binder = "", nil, false, ""
			out.Cards[id] = r
		}
	}
	return out, nil
}

// MemberReader reads sources with one member's access, and only while the member who bound the card can view them too;
// a page in the trash counts as not found.
func MemberReader(ctx context.Context, srv *live.Server, uid int64) Reader {
	return memberReader(ctx, srv, uid, func(_ sourceKey, load func() (*Data, int64, error)) (*Data, error) {
		d, _, err := load()
		return d, err
	})
}

func memberReader(ctx context.Context, srv *live.Server, uid int64, source func(sourceKey, func() (*Data, int64, error)) (*Data, error)) Reader {
	return func(page, kind string, by int64) (string, *Data, error) {
		title, seq, err := visible(ctx, srv, uid, by, page, kind)
		if err != nil {
			return title, nil, err
		}
		d, err := source(sourceKey{page, kind, seq}, func() (*Data, int64, error) {
			v, err := srv.View(ctx, uid, page, kind)
			return NewData(v.Records, time.Now()), v.Seq, err
		})
		return title, d, err
	}
}

// visible checks that uid and by, who bound the card, may both view the source; an errBinder error still has its title.
func visible(ctx context.Context, srv *live.Server, uid, by int64, page, kind string) (title string, seq int64, err error) {
	if uid == 0 {
		return "", 0, pages.ErrForbidden
	}
	if title, seq, err = srv.Visible(ctx, uid, page, kind); err != nil {
		return "", 0, err
	}
	if by == uid {
		return title, seq, nil
	}
	if by == 0 {
		return title, 0, errors.Join(errBinder, pages.ErrForbidden)
	}
	if _, _, err = srv.Visible(ctx, by, page, kind); err != nil {
		return title, 0, errors.Join(errBinder, err)
	}
	return title, seq, nil
}

// Exposed lists the source pages whose data a public link to the dashboard shows, read as its owner uid; none while
// public data is off.
func Exposed(ctx context.Context, srv *live.Server, uid int64, pageID string) ([]MetaItem, error) {
	v, err := srv.View(ctx, uid, pageID, Kind.Name)
	if err != nil {
		return nil, err
	}
	d := Load(v.Records)
	if !d.Public {
		return nil, nil
	}
	var out []MetaItem
	for _, c := range d.Cards {
		if c.Type == "text" || c.Source == nil || slices.ContainsFunc(out, func(m MetaItem) bool { return m.ID == c.Source.Page }) {
			continue
		}
		title, _, err := visible(ctx, srv, uid, c.By, c.Source.Page, c.Source.Kind)
		var notLive *live.NotLiveError
		switch {
		case err == nil:
			out = append(out, MetaItem{ID: c.Source.Page, Name: title})
		case errors.Is(err, pages.ErrForbidden), errors.Is(err, pages.ErrNotFound), errors.As(err, &notLive):
		default:
			return nil, err
		}
	}
	return out, nil
}

// source shares one page's data at one seq between the readers of a refresh; the caller has just checked the reader's
// access. It is dropped after RefreshEvery, so NOW() and TODAY() in a sheet are never older than that.
func (s *Service) source(k sourceKey, load func() (*Data, int64, error)) (*Data, error) {
	s.mu.Lock()
	d := s.shared[k]
	s.mu.Unlock()
	if d != nil {
		return d, nil
	}
	d, seq, err := load()
	if err != nil {
		return nil, err
	}
	k.seq = seq
	s.mu.Lock()
	defer s.mu.Unlock()
	if first := s.shared[k]; first != nil {
		return first, nil
	}
	if len(s.shared) < maxShared {
		s.shared[k] = d
		time.AfterFunc(RefreshEvery, func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			delete(s.shared, k)
		})
	}
	return d, nil
}

func (s *Service) nameOf(ctx context.Context) func(int64) string {
	if s.names == nil {
		return nil
	}
	known := map[int64]string{}
	return func(id int64) string {
		if n, ok := known[id]; ok {
			return n
		}
		n, err := s.names(ctx, id)
		if err != nil || n == "" {
			n = fmt.Sprint(id)
		}
		known[id] = n
		return n
	}
}

func (s *Service) watch(pageID string, d *Dashboard) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, src := range s.bound[pageID] {
		delete(s.watched[src], pageID)
		if len(s.watched[src]) == 0 {
			delete(s.watched, src)
		}
	}
	var srcs []string
	for _, c := range d.Cards {
		if c.Source == nil || slices.Contains(srcs, c.Source.Page) {
			continue
		}
		srcs = append(srcs, c.Source.Page)
		if s.watched[c.Source.Page] == nil {
			s.watched[c.Source.Page] = map[string]bool{}
		}
		s.watched[c.Source.Page][pageID] = true
	}
	s.bound[pageID] = srcs
}

// Changed is called after any live commit: dashboards that someone read from that page get a refresh signal,
// at most one per RefreshEvery plus one at the end of a busy window.
func (s *Service) Changed(pageID string) {
	s.mu.Lock()
	dashes := slices.Collect(maps.Keys(s.watched[pageID]))
	s.mu.Unlock()
	for _, d := range dashes {
		s.signal(d)
	}
}

func (s *Service) signal(dash string) {
	s.mu.Lock()
	if s.held[dash] {
		s.dirty[dash] = true
		s.mu.Unlock()
		return
	}
	s.held[dash] = true
	s.mu.Unlock()
	s.publish(dash)
	time.AfterFunc(s.every, func() {
		s.mu.Lock()
		again := s.dirty[dash]
		delete(s.held, dash)
		delete(s.dirty, dash)
		s.mu.Unlock()
		if again {
			s.signal(dash)
		}
	})
}
