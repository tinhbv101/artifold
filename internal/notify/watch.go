package notify

import (
	"context"
	"errors"
	"log"
	"slices"
	"strconv"
	"strings"
)

const (
	WatchDefault = "default"
	WatchOn      = "watch"
	WatchMute    = "mute"
	KindVersion  = "version"
)

var ErrBadWatch = errors.New("notify: unknown watch mode")

// Watch returns userID's mode for pageID, WatchDefault when none is set.
func (s *Store) Watch(ctx context.Context, userID int64, pageID string) (string, error) {
	mode := WatchDefault
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(max(mode), ?) FROM page_watch WHERE user_id = ? AND page_id = ?`,
		WatchDefault, userID, pageID).Scan(&mode)
	return mode, err
}

// SetWatch stores userID's mode for pageID; WatchDefault clears it.
func (s *Store) SetWatch(ctx context.Context, userID int64, pageID, mode string) error {
	var err error
	switch mode {
	case WatchDefault:
		_, err = s.db.ExecContext(ctx, `DELETE FROM page_watch WHERE user_id = ? AND page_id = ?`, userID, pageID)
	case WatchOn, WatchMute:
		_, err = s.db.ExecContext(ctx, `INSERT INTO page_watch(user_id, page_id, mode) VALUES (?, ?, ?)
			ON CONFLICT(user_id, page_id) DO UPDATE SET mode = excluded.mode`, userID, pageID, mode)
	default:
		err = ErrBadWatch
	}
	return err
}

func (s *Store) watchers(ctx context.Context, pageID, mode string) ([]int64, error) {
	return s.userIDs(ctx, `SELECT user_id FROM page_watch WHERE page_id = ? AND mode = ?`, pageID, mode)
}

// commenters lists who commented on pageID before commentID.
func (s *Store) commenters(ctx context.Context, pageID string, commentID int64) ([]int64, error) {
	return s.userIDs(ctx, `SELECT DISTINCT user_id FROM page_comments WHERE page_id = ? AND id < ? AND bot_name = ''`, pageID, commentID)
}

func (s *Store) userIDs(ctx context.Context, q string, args ...any) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// muteExempt notes reach a user who muted the page: direct mentions, approvals that wait for them, and notices about their
// own page, rule or request.
func muteExempt(n Note) bool {
	return n.Kind == "mention" || n.Kind == KindRetention || n.Kind == KindAudience || n.Kind == KindOwner || n.Kind == KindEvent || n.Kind == KindTimeOff || n.Kind == KindGoal || approvalNote(n.Kind) || (n.Kind == KindAutomation && strings.HasPrefix(n.Ref, "p"))
}

// unmuted drops notes for users who muted the page, keeping muteExempt ones.
func (s *Store) unmuted(ctx context.Context, notes []Note) ([]Note, error) {
	muted := map[string][]int64{}
	for _, n := range notes {
		if _, ok := muted[n.PageID]; ok || muteExempt(n) {
			continue
		}
		ids, err := s.watchers(ctx, n.PageID, WatchMute)
		if err != nil {
			return nil, err
		}
		muted[n.PageID] = ids
	}
	return slices.DeleteFunc(notes, func(n Note) bool {
		return !muteExempt(n) && slices.Contains(muted[n.PageID], n.UserID)
	}), nil
}

// addWatchers gives every watcher of pageID at least kind.
func (s *Service) addWatchers(ctx context.Context, pageID, kind string, r recipients) {
	ids, err := s.store.watchers(ctx, pageID, WatchOn)
	if err != nil {
		log.Printf("notify watchers %s: %v", pageID, err)
		return
	}
	for _, id := range ids {
		r.add(id, kind)
	}
}

// Version tells the page's watchers that actorID published version.
func (s *Service) Version(ctx context.Context, pageID string, actorID int64, version int) {
	if actorID == 0 {
		return
	}
	r := recipients{}
	s.addWatchers(ctx, pageID, KindVersion, r)
	if len(r) == 0 {
		return
	}
	viewers, err := s.pages.Viewers(ctx, pageID)
	if err != nil {
		log.Printf("notify version %s: %v", pageID, err)
		return
	}
	s.send(ctx, pageID, actorID, "v"+strconv.Itoa(version), r, viewers)
}
