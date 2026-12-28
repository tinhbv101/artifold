package agenda

import (
	"context"
	"slices"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/timeoff"
)

func (s *Service) withAway(ctx context.Context, u auth.User, q Range, l List) (List, error) {
	if s.d.TimeOff == nil || u.External || q.Page != "" || q.Kind != "" && q.Kind != KindAway {
		return l, nil
	}
	person := int64(0)
	if q.Mine {
		person = u.ID
	}
	people, more, err := s.d.TimeOff.List(ctx, u, timeoff.Query{From: q.From, To: q.To, Person: person})
	if err != nil {
		return List{}, err
	}
	holidays, err := s.d.TimeOff.Holidays(ctx, u, q.From, q.To)
	if err != nil {
		return List{}, err
	}
	for _, o := range people {
		e := awayEntry(o)
		if e.Mine = o.UserID == u.ID; e.Mine {
			e.Path = timeoff.Path
		} else if o.CanEdit {
			e.Path = timeoff.PathOf(o.UserID)
		}
		l.Entries = append(l.Entries, e)
	}
	for _, h := range holidays {
		e := awayEntry(timeoff.Entry{ID: h.ID, Name: h.Name, From: h.From, To: h.To, Part: timeoff.Whole})
		e.Mine = true
		l.Entries = append(l.Entries, e)
	}
	slices.SortStableFunc(l.Entries, byDay)
	l.Partial = l.Partial || more
	return l, nil
}

func awayEntry(o timeoff.Entry) Entry {
	return Entry{Kind: KindAway, ID: strconv.FormatInt(o.ID, 10), Title: o.Name, Day: o.From, Away: &o}
}
