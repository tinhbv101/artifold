package live

import (
	"context"
	"errors"
	"os"

	"teampages/internal/pages"
)

// EditFunc turns a snapshot into one batch; it may run again on a newer snapshot, so it must not have side effects.
type EditFunc func(seq int64, recs []Record) ([]Op, error)

// View is a live page as one member sees it.
type View struct {
	Page    pages.Page
	Seq     int64
	Records []Record
	Online  []Author // editors with an open stream
}

// View returns a live page of kind for any member who can view it, seeding it on first touch.
func (s *Server) View(ctx context.Context, userID int64, pageID, kind string) (View, error) {
	p, _, err := s.livePage(ctx, userID, pageID, kind)
	if err != nil {
		return View{}, err
	}
	seq, recs, err := s.store.Snapshot(ctx, pageID)
	if err != nil {
		return View{}, err
	}
	return View{Page: p, Seq: seq, Records: recs, Online: s.hub.Editors(pageID)}, nil
}

// Visible is View without the records: it checks that the user may view the live page of kind now and returns its title and seq.
func (s *Server) Visible(ctx context.Context, userID int64, pageID, kind string) (string, int64, error) {
	p, _, err := s.livePage(ctx, userID, pageID, kind)
	if err != nil {
		return "", 0, err
	}
	seq, err := s.store.Seq(ctx, pageID)
	return p.Title, seq, err
}

// Update runs fn for an editor and commits its ops as one batch, broadcast like a browser POST.
func (s *Server) Update(ctx context.Context, userID int64, pageID, kind string, maxOps int, fn EditFunc) (int64, error) {
	p, k, err := s.livePage(ctx, userID, pageID, kind)
	if err != nil {
		return 0, err
	}
	if p.MyRole < pages.RoleEdit {
		return 0, pages.ErrForbidden
	}
	if !s.allow(rateKey{userID, pageID, false}, batchesPerSecond) {
		return 0, ErrRate
	}
	a, err := s.author(ctx, userID)
	if err != nil {
		return 0, err
	}
	a.Source = sourceOf(ctx)
	guarded := func(seq int64, recs []Record) ([]Op, error) {
		ops, err := fn(seq, recs)
		if err == nil {
			err = s.guard(ctx, pageID, k, a, ops)
		}
		return ops, err
	}
	return s.edit(apiWrite(ctx), pageID, k, a, maxOps, guarded)
}

// EditAsSystem is Update for the server's own writes: no access check, attributed to no user (id 0).
func (s *Server) EditAsSystem(ctx context.Context, pageID, kind string, maxOps int, fn EditFunc) (int64, error) {
	k, ok := s.kinds[kind]
	if !ok {
		return 0, ErrNotLive
	}
	return s.edit(ctx, pageID, k, Author{}, maxOps, fn)
}

// optimisticTries is how many unlocked computes edit tries before computing under the lock.
const optimisticTries = 3

// edit runs editOnce, and once more after a reclaim when the batch hit the record cap.
func (s *Server) edit(ctx context.Context, pageID string, k Kind, a Author, maxOps int, fn EditFunc) (int64, error) {
	seq, err := s.editOnce(ctx, pageID, k, a, maxOps, fn)
	if s.reclaim(ctx, pageID, k, nil, err) { // fn recomputes from the reclaimed snapshot, so nothing to protect
		seq, err = s.editOnce(ctx, pageID, k, a, maxOps, fn)
	}
	return seq, err
}

// editOnce computes outside writeMu and commits only if the page seq is unchanged; after optimisticTries
// misses it computes under the lock, so a busy page still makes progress. fn may run more than once.
func (s *Server) editOnce(ctx context.Context, pageID string, k Kind, a Author, maxOps int, fn EditFunc) (int64, error) {
	for try := range optimisticTries {
		seq, ops, err := s.compute(ctx, pageID, fn)
		if err != nil || len(ops) == 0 {
			return seq, err
		}
		if try == 0 {
			if err := s.quota(ctx, pageID, a, ops); err != nil {
				return seq, err
			}
			s.beforeCommit(ctx, pageID, k, a, ops)
		}
		if res, ok, err := s.commitIfSeq(ctx, pageID, seq, a, ops, k, maxOps); ok || err != nil {
			return res.Seq, err
		}
	}
	return s.lockedEdit(ctx, pageID, k, a, maxOps, fn)
}

func (s *Server) compute(ctx context.Context, pageID string, fn EditFunc) (int64, []Op, error) {
	seq, recs, err := s.store.Snapshot(ctx, pageID)
	if err != nil {
		return 0, nil, err
	}
	ops, err := fn(seq, recs)
	return seq, ops, err
}

// commitIfSeq commits when the page is still at seq; ok is false when another write got there first.
func (s *Server) commitIfSeq(ctx context.Context, pageID string, seq int64, a Author, ops []Op, k Kind, maxOps int) (res Result, ok bool, err error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock() // deferred so a panic in commit or a publish cannot leave the lock held
	cur, err := s.store.Seq(ctx, pageID)
	if err != nil || cur != seq {
		return Result{}, false, err
	}
	res, err = s.commit(ctx, pageID, a, ops, k, maxOps)
	return res, true, err
}

func (s *Server) lockedEdit(ctx context.Context, pageID string, k Kind, a Author, maxOps int, fn EditFunc) (int64, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	seq, ops, err := s.compute(ctx, pageID, fn)
	if err != nil || len(ops) == 0 {
		return seq, err
	}
	res, err := s.commit(ctx, pageID, a, ops, k, maxOps)
	return res.Seq, err
}

// Editors lists users who can edit and have the page open.
func (s *Server) Editors(pageID string) []Author { return s.hub.Editors(pageID) }

// Peek is View without side effects: a never-opened page shows its seed content but nothing is written.
func (s *Server) Peek(ctx context.Context, userID int64, pageID, kind string) (View, error) {
	p, err := s.pages.Access(ctx, userID, pageID)
	if err != nil {
		return View{}, err
	}
	k, ok := s.kinds[p.LiveKind]
	if !ok || k.Name != kind {
		return View{}, &NotLiveError{Kind: k.Name}
	}
	return s.PeekPage(ctx, p)
}

// PeekPage is Peek for a page whose access the caller has checked, also one in the trash.
func (s *Server) PeekPage(ctx context.Context, p pages.Page) (View, error) {
	k, ok := s.kinds[p.LiveKind]
	if !ok {
		return View{}, &NotLiveError{}
	}
	seq, recs, err := s.store.Snapshot(ctx, p.ID)
	if err != nil || seq > 0 || k.ParseSeed == nil {
		return View{Page: p, Seq: seq, Records: recs}, err
	}
	ops, err := s.seedOps(ctx, k, p.ID, p.CurrentVersion)
	if err != nil {
		return View{}, err
	}
	recs = make([]Record, 0, len(ops))
	for _, o := range ops {
		if o.Op == "set" {
			recs = append(recs, Record{Coll: o.Coll, ID: o.ID, Data: o.Data})
		}
	}
	return View{Page: p, Records: recs}, nil
}

func (s *Server) seedOps(ctx context.Context, k Kind, pageID string, version int) ([]Op, error) {
	b, err := os.ReadFile(s.pages.FileOnDisk(pageID, version, k.SeedFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	ops, perr := k.ParseSeed(b)
	if perr != nil {
		if ops, perr = k.ParseSeed(nil); perr != nil {
			return nil, perr
		}
	}
	_, ops, err = s.seedAs(ctx, k, pageID, version, ops)
	return ops, err
}
