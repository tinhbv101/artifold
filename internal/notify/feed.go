package notify

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

// Item is a note whose page the user can still view, with what a list shows.
type Item struct {
	Note
	PageTitle, ActorName string
	// Memo is the own words of a reminder.
	Memo string
}

// Viewer is satisfied by *pages.Service.
type Viewer interface {
	Access(ctx context.Context, userID int64, pageID string) (pages.Page, error)
	VisibleTitles(ctx context.Context, u auth.User, ids []string) (map[string]string, error)
}

// Namer is satisfied by *auth.Store.
type Namer interface {
	UserByID(ctx context.Context, id int64) (auth.User, error)
}

// Feed returns up to limit viewable notes older than beforeID (0 = newest) and the unread count of all viewable ones.
func (s *Store) Feed(ctx context.Context, pv Viewer, users Namer, userID, beforeID int64, limit int) ([]Item, int, error) {
	// Retention keeps at most maxPerUser rows, so one scan sees them all.
	all, err := s.List(ctx, userID, 0, maxPerUser)
	if err != nil {
		return nil, 0, err
	}
	return s.feed(ctx, pv, users, userID, all, beforeID, limit)
}

// SnoozedFeed returns userID's snoozed notes on pages they can still view, soonest wake first.
func (s *Store) SnoozedFeed(ctx context.Context, pv Viewer, users Namer, userID int64) ([]Item, error) {
	all, err := s.ListSnoozed(ctx, userID)
	if err != nil {
		return nil, err
	}
	items, _, err := s.feed(ctx, pv, users, userID, all, 0, len(all))
	return items, err
}

func (s *Store) feed(ctx context.Context, pv Viewer, users Namer, userID int64, all []Note, beforeID int64, limit int) ([]Item, int, error) {
	viewer, err := users.UserByID(ctx, userID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, 0, err
	}
	inBatches, err := openTitles(ctx, pv, userID, all)
	if err != nil {
		return nil, 0, err
	}
	events, err := s.openEvents(ctx, userID, all)
	if err != nil {
		return nil, 0, err
	}
	titles := map[string]*string{} // nil = no longer viewable
	names := map[int64]string{}
	var items []Item
	unread := 0
	cursor := slices.IndexFunc(all, func(n Note) bool { return n.ID == beforeID })
	for i, n := range all {
		past := beforeID == 0 || i > cursor && (cursor >= 0 || n.ID < beforeID)
		want := len(items) < limit && past
		if n.Read && !want {
			continue
		}
		title, seen := titles[n.PageID]
		if n.Kind == KindBulk {
			open, ok, err := openBulk(n, inBatches)
			if err != nil {
				return nil, 0, err
			}
			if !ok {
				continue
			}
			n, title = open, new(string)
		} else if n.Kind == KindEvent {
			if n.Ref = events[n.Ref]; n.Ref == "" {
				continue
			}
			title = new(string)
		} else if !seen {
			p, err := pv.Access(ctx, userID, n.PageID)
			switch {
			case errors.Is(err, pages.ErrNotFound):
			case err != nil:
				return nil, 0, err
			default:
				title = &p.Title
			}
			titles[n.PageID] = title
		}
		if title == nil && (PasskeyText(n.Kind) != "" || n.Kind == KindOwner && n.PageID == "" || n.Kind == KindTimeOff || n.Kind == KindGoal || n.Kind == KindAutomation && strings.HasPrefix(n.Ref, "p")) {
			title = new(string)
		}
		if title == nil && n.Kind != KindReminder {
			continue
		}
		if !n.Read {
			unread++
		}
		if !want {
			continue
		}
		name, ok := names[n.ActorID]
		if n.ActorID == 0 {
			name, ok = GuestName, true
		}
		if !ok {
			u, err := users.UserByID(ctx, n.ActorID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, 0, err
			}
			name = u.Name
			if name == "" && viewer.External {
				name = "Thành viên"
			} else if name == "" {
				name = u.Email
			}
			names[n.ActorID] = name
		}
		it := Item{Note: n}
		if n.Kind == KindReminder {
			if it, err = s.reminderItem(ctx, n, title); err != nil {
				return nil, 0, err
			}
		} else {
			it.PageTitle = *title
		}
		it.ActorName = name
		items = append(items, it)
	}
	return items, unread, nil
}

// Person is someone who can view a page and the token that mentions them.
type Person struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Token string `json:"token"`
}

// PageViewers is satisfied by *pages.Service.
type PageViewers interface {
	Viewer
	Viewers(ctx context.Context, pageID string) ([]auth.User, error)
}

// People lists who can view pageID and can be mentioned; userID must be one of them.
func People(ctx context.Context, ps PageViewers, userID int64, pageID string) ([]Person, error) {
	if _, err := ps.Access(ctx, userID, pageID); err != nil {
		return nil, err
	}
	viewers, err := ps.Viewers(ctx, pageID)
	if err != nil {
		return nil, err
	}
	out := make([]Person, 0, len(viewers))
	for _, v := range viewers {
		if tok := mentionToken(v, viewers); tok != "" {
			out = append(out, Person{v.ID, v.Name, v.Email, tok})
		}
	}
	return out, nil
}

// mentionToken is the first of @localpart, @full@email that Mentions resolves back to u alone, else "".
func mentionToken(u auth.User, viewers []auth.User) string {
	email := auth.NormalizeEmail(u.Email)
	local, _, _ := strings.Cut(email, "@")
	for _, tok := range []string{"@" + local, "@" + email} {
		if ids := Mentions(tok, viewers); len(ids) == 1 && ids[0] == u.ID {
			return tok
		}
	}
	return ""
}
