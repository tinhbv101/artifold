package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"slices"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// KindBulk tells someone what one person's change to several pages gave them. It has no page: its Ref holds the ids as
// stored, and in a feed the pages that the reader can open now, with their titles.
const KindBulk = "bulk"

const bulkTitles = 3

type bulkPage struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

type bulkRef struct {
	Shared []bulkPage `json:"shared,omitempty"`
	Opened []bulkPage `json:"opened,omitempty"`
}

func (r bulkRef) ids() []string {
	var out []string
	for _, p := range slices.Concat(r.Shared, r.Opened) {
		out = append(out, p.ID)
	}
	return out
}

// Batch stores one note per person, however many pages the batch shared with them or opened below their own.
func (s *Service) Batch(ctx context.Context, b pages.Batch) {
	people := map[int64]*bulkRef{}
	get := func(id int64) *bulkRef {
		if people[id] == nil {
			people[id] = &bulkRef{}
		}
		return people[id]
	}
	for email, ids := range b.Shared {
		u, err := s.users.UserByEmail(ctx, email)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			log.Printf("notify batch: %v", err)
			continue
		}
		for _, id := range ids {
			get(u.ID).Shared = append(get(u.ID).Shared, bulkPage{ID: id})
		}
	}
	for owner, ids := range b.Opened {
		for _, id := range ids {
			get(owner).Opened = append(get(owner).Opened, bulkPage{ID: id})
		}
	}
	delete(people, b.Actor.ID)
	for _, id := range slices.Sorted(maps.Keys(people)) {
		if err := s.batchNote(ctx, b.Actor.ID, id, *people[id]); err != nil {
			log.Printf("notify batch for %d: %v", id, err)
		}
	}
}

func (s *Service) batchNote(ctx context.Context, actorID, userID int64, r bulkRef) error {
	titles, err := s.pages.VisibleTitles(ctx, auth.User{ID: userID}, r.ids())
	if err != nil {
		return err
	}
	muted, err := s.store.mutedPages(ctx, userID)
	if err != nil {
		return err
	}
	r.Shared = slices.DeleteFunc(r.Shared, func(p bulkPage) bool { return titles[p.ID] == "" || slices.Contains(muted, p.ID) })
	unread, err := s.store.unreadOpened(ctx, userID)
	if err != nil {
		return err
	}
	var opened []bulkPage
	for _, p := range r.Opened {
		if slices.Contains(unread, p.ID) {
			continue
		}
		told, err := s.store.unreadKind(ctx, userID, p.ID, KindAudience)
		if err != nil {
			return err
		}
		if !told && titles[p.ID] != "" {
			opened = append(opened, p)
		}
	}
	r.Opened = opened
	n := Note{UserID: userID, ActorID: actorID, Kind: KindBulk}
	switch {
	case len(r.ids()) == 0:
		return nil
	case len(r.ids()) > 1:
		words, err := json.Marshal(r)
		if err != nil {
			return err
		}
		n.Ref = string(words)
	case len(r.Shared) == 1:
		n.Kind, n.PageID = "share", r.Shared[0].ID
	default:
		n.Kind, n.PageID = KindAudience, r.Opened[0].ID
	}
	return s.insert(ctx, []Note{n})
}

func (s *Store) unreadOpened(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.value ->> 'id' FROM notifications n, json_each(n.ref, '$.opened') p
		WHERE n.user_id = ? AND n.kind = ? AND n.read_at IS NULL`, userID, KindBulk)
	return texts(rows, err)
}

func (s *Store) mutedPages(ctx context.Context, userID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT page_id FROM page_watch WHERE user_id = ? AND mode = ?`, userID, WatchMute)
	return texts(rows, err)
}

func texts(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// OpenBulk is a KindBulk note as its person may see it now; ok is false when they can open none of its pages.
func OpenBulk(ctx context.Context, pv Viewer, n Note) (open Note, ok bool, err error) {
	titles, err := openTitles(ctx, pv, n.UserID, []Note{n})
	if err != nil {
		return n, false, err
	}
	return openBulk(n, titles)
}

func openTitles(ctx context.Context, pv Viewer, userID int64, notes []Note) (map[string]string, error) {
	var ids []string
	for _, n := range notes {
		if n.Kind != KindBulk {
			continue
		}
		var r bulkRef
		if err := json.Unmarshal([]byte(n.Ref), &r); err != nil {
			return nil, err
		}
		ids = append(ids, r.ids()...)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	titles, err := pv.VisibleTitles(ctx, auth.User{ID: userID}, ids)
	if err != nil {
		return nil, err
	}
	for id := range titles {
		if _, err := pv.Access(ctx, userID, id); errors.Is(err, pages.ErrNotFound) {
			return nil, nil
		} else if err != nil {
			return nil, err
		}
		break
	}
	return titles, nil
}

func openBulk(n Note, titles map[string]string) (open Note, ok bool, err error) {
	var r bulkRef
	if err := json.Unmarshal([]byte(n.Ref), &r); err != nil {
		return n, false, err
	}
	for _, list := range []*[]bulkPage{&r.Shared, &r.Opened} {
		*list = slices.DeleteFunc(*list, func(p bulkPage) bool { return titles[p.ID] == "" })
		for i, p := range *list {
			(*list)[i].Title = titles[p.ID]
		}
	}
	if len(r.ids()) == 0 {
		return n, false, nil
	}
	words, err := json.Marshal(r)
	n.Ref = string(words)
	return n, err == nil, err
}

// BulkText is what a KindBulk note of a feed says; "" for other kinds.
func BulkText(lang string, n Note, actor string) string {
	var r bulkRef
	if n.Kind != KindBulk || json.Unmarshal([]byte(n.Ref), &r) != nil {
		return ""
	}
	var out []string
	say := func(ps []bulkPage, one, many string) {
		if len(ps) == 1 {
			out = append(out, i18n.Phrase(lang, one, actor, "“"+ps[0].Title+"”"))
		} else if len(ps) > 1 {
			out = append(out, i18n.Phrase(lang, many, actor, len(ps), bulkNames(lang, ps)))
		}
	}
	say(r.Shared, "{0} chia sẻ {1} với bạn", "{0} đã chia sẻ {1} trang với bạn: {2}")
	say(r.Opened, "{0} cho thêm người xem {1}, qua trang cha", "{0} đã cho thêm người xem {1} trang của bạn, qua trang cha: {2}")
	return strings.Join(out, ". ")
}

func bulkNames(lang string, ps []bulkPage) string {
	var names []string
	for _, p := range ps[:min(bulkTitles, len(ps))] {
		names = append(names, "“"+p.Title+"”")
	}
	if rest := len(ps) - bulkTitles; rest > 0 {
		return i18n.Phrase(lang, "{0} và {1} trang khác", strings.Join(names, ", "), rest)
	}
	return strings.Join(names, ", ")
}

// BulkShared lists the pages that a KindBulk note says were shared.
func BulkShared(n Note) []string {
	var r bulkRef
	if err := json.Unmarshal([]byte(n.Ref), &r); err != nil {
		return nil
	}
	return bulkRef{Shared: r.Shared}.ids()
}

// BulkPath is the app path that a KindBulk note opens.
func BulkPath(n Note) string {
	var r bulkRef
	if json.Unmarshal([]byte(n.Ref), &r) == nil && len(r.Shared) > 0 {
		return "/?tab=shared"
	}
	return "/"
}
