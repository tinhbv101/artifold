package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

// Pages is satisfied by *pages.Service.
type Pages interface {
	Viewers(ctx context.Context, pageID string) ([]auth.User, error)
	OwnerVersion(ctx context.Context, pageID string) (owner int64, version int, err error)
	Access(ctx context.Context, userID int64, id string) (pages.Page, error)
	VisibleTitles(ctx context.Context, u auth.User, ids []string) (map[string]string, error)
}

// Users is satisfied by *auth.Store.
type Users interface {
	UserByEmail(ctx context.Context, email string) (auth.User, error)
}

// ReadLiveFunc matches (*live.Store).Snapshot.
type ReadLiveFunc func(ctx context.Context, pageID string) (int64, []live.Record, error)

// Service turns comments, design threads and shares into notes; errors are logged, never returned to the writer.
type Service struct {
	store    *Store
	pages    Pages
	users    Users
	readLive ReadLiveFunc
	onNew    func([]Note)
}

func New(store *Store, pages Pages, users Users) *Service {
	return &Service{store: store, pages: pages, users: users}
}

// ReadLive sets how design thread participants are read; set once before use.
func (s *Service) ReadLive(fn ReadLiveFunc) { s.readLive = fn }

// OnNew registers fn to get every inserted batch; it runs synchronously, so fn must not block.
func (s *Service) OnNew(fn func([]Note)) { s.onNew = fn }

// Higher rank wins when one event reaches a user more than one way.
var rank = map[string]int{"comment": 1, "reply": 2, "mention": 3, "share": 4, KindReviewRequest: 5, KindReviewDecision: 5, KindAssign: 6, KindDue: 6, KindSuggest: 1, KindVersion: 1}

type recipients map[int64]string

func (r recipients) add(id int64, kind string) {
	if rank[kind] > rank[r[id]] {
		r[id] = kind
	}
}

// PageComment notifies mentioned viewers, those who commented before and the page owner.
func (s *Service) PageComment(ctx context.Context, pageID string, actor auth.User, commentID int64, body string) {
	if actor.ID == 0 {
		return
	}
	viewers, owner, err := s.audience(ctx, pageID)
	if err != nil {
		log.Printf("notify comment %s: %v", pageID, err)
		return
	}
	r := recipients{}
	r.add(owner, "comment")
	s.addWatchers(ctx, pageID, "comment", r)
	earlier, err := s.store.commenters(ctx, pageID, commentID)
	if err != nil {
		log.Printf("notify commenters %s: %v", pageID, err)
	}
	for _, id := range earlier {
		if id != owner {
			r.add(id, "reply")
		}
	}
	for _, id := range Mentions(body, viewers) {
		r.add(id, "mention")
	}
	s.send(ctx, pageID, actor.ID, "c"+strconv.FormatInt(commentID, 10), r, viewers)
}

type liveComment struct {
	UID    int64  `json:"uid"`
	Text   string `json:"text"`
	Parent string `json:"parent"`
}

// LiveComments notifies for each newly created comment on a design or whiteboard page: mentions, earlier thread participants, the owner.
func (s *Service) LiveComments(ctx context.Context, pageID string, a live.Author, created []live.Record) {
	if a.ID == 0 || !hasComment(created) {
		return
	}
	viewers, owner, err := s.audience(ctx, pageID)
	if err != nil {
		log.Printf("notify comments %s: %v", pageID, err)
		return
	}
	_, recs, err := s.readLive(ctx, pageID)
	if err != nil {
		log.Printf("notify comments %s: %v", pageID, err)
		return
	}
	for _, c := range created {
		if c.Coll != "comments" || c.Deleted {
			continue
		}
		var d liveComment
		if err := json.Unmarshal(c.Data, &d); err != nil {
			log.Printf("notify comments %s/%s: %v", pageID, c.ID, err)
			continue
		}
		thread := d.Parent
		if thread == "" {
			thread = c.ID
		}
		r := recipients{}
		r.add(owner, "comment")
		s.addWatchers(ctx, pageID, "comment", r)
		for _, p := range recs {
			var pd liveComment
			if p.Coll != "comments" || p.ID == c.ID || json.Unmarshal(p.Data, &pd) != nil {
				continue
			}
			// The live store may already hold later replies, so only earlier seqs count; the root always does.
			if p.ID == thread || (pd.Parent == thread && p.Seq < c.Seq) {
				r.add(pd.UID, "reply")
			}
		}
		for _, id := range Mentions(d.Text, viewers) {
			r.add(id, "mention")
		}
		s.send(ctx, pageID, a.ID, "t"+thread, r, viewers)
	}
}

func hasComment(recs []live.Record) bool {
	for _, r := range recs {
		if r.Coll == "comments" && !r.Deleted {
			return true
		}
	}
	return false
}

// Share notifies an existing user who was newly given access.
func (s *Service) Share(ctx context.Context, pageID string, actor auth.User, email string) {
	if actor.ID == 0 {
		return
	}
	u, err := s.users.UserByEmail(ctx, email)
	if errors.Is(err, sql.ErrNoRows) {
		return // pending emails see the page when they first sign in
	}
	if err != nil {
		log.Printf("notify share %s: %v", pageID, err)
		return
	}
	viewers, err := s.pages.Viewers(ctx, pageID)
	if err != nil {
		log.Printf("notify share %s: %v", pageID, err)
		return
	}
	s.send(ctx, pageID, actor.ID, "", recipients{u.ID: "share"}, viewers)
}

func (s *Service) audience(ctx context.Context, pageID string) ([]auth.User, int64, error) {
	viewers, err := s.pages.Viewers(ctx, pageID)
	if err != nil {
		return nil, 0, err
	}
	owner, _, err := s.pages.OwnerVersion(ctx, pageID)
	return viewers, owner, err
}

// send stores one note per recipient who can view the page now, never the actor nor anyone who muted the page.
func (s *Service) send(ctx context.Context, pageID string, actorID int64, ref string, r recipients, viewers []auth.User) {
	var notes []Note
	for _, v := range viewers {
		if kind, ok := r[v.ID]; ok && v.ID != actorID {
			notes = append(notes, Note{UserID: v.ID, ActorID: actorID, Kind: kind, PageID: pageID, Ref: ref})
		}
	}
	if err := s.insert(ctx, notes); err != nil {
		log.Printf("notify %s: %v", pageID, err)
	}
}
