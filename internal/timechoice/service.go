// Package timechoice asks people which of several times suits them and turns the chosen one into a team event.
package timechoice

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"slices"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/teamevents"
	"teampages/internal/timeoff"
)

// Limits of one question, of what one author asks in 24 hours, of their open questions to the same person, and of one list.
const (
	MinSlots   = 2
	MaxSlots   = 20
	MinMinutes = 5
	MaxMinutes = 24 * 60
	MaxPeople  = 200
	MaxListed  = 200

	MaxADay       = 20
	MaxSamePerson = 5

	AheadDays  = 366
	remindLead = 24 * time.Hour
)

// What a person answers for a slot; "" while they have not.
const (
	Yes   = "yes"
	Maybe = "maybe"
	No    = "no"
)

// States of a question.
const (
	Open    = "open"
	Decided = "decided"
	Closed  = "closed"
)

// Why a slot is marked for the person who reads it.
const (
	Away    = "away"
	Busy    = "busy"
	Unknown = "unknown"
)

// Slot is one of the offered times; N counts from 1. Taken marks it for the reader alone, never for anyone else.
// Over means that it has begun, so it can be neither answered nor chosen.
type Slot struct {
	N              int
	Start, End     time.Time
	Yes, Maybe, No int
	Mine, Taken    string
	Over           bool
}

// Person is someone who was asked. Answers has one word for each slot. Away holds the slots during their days away and is
// only filled for a reader who may decide.
type Person struct {
	ID          int64
	Name, Email string
	Answers     []string
	Away        []int
}

// Choice is a question as a given reader may see it. People, the counts of the slots and Taken are only filled by Get.
// EventID is empty when the reader cannot see the event.
type Choice struct {
	ID                 string
	Title, Place, Note string
	Zone               string
	Minutes            int
	Slots              []Slot
	Closes             time.Time
	Private            bool
	WorkspaceID        int64
	WorkspaceName      string
	Author             string
	State              string
	Chosen             int
	EventID            string
	Asked, CanDecide   bool
	Answered, Total    int
	People             []Person
	authorID           int64
}

// Path is the app path of the question.
func (c Choice) Path() string { return PathOf(c.ID) }

// Location is the time zone the question was asked in.
func (c Choice) Location() *time.Location {
	if loc, ok := teamevents.Zone(c.Zone); ok {
		return loc
	}
	return time.UTC
}

func (c Choice) slot(n int) (Slot, bool) {
	if n < 1 || n > len(c.Slots) {
		return Slot{}, false
	}
	return c.Slots[n-1], true
}

// Deps are what the service needs. Push sends notes that are already stored.
type Deps struct {
	DB         *sql.DB
	Events     *teamevents.Service
	TimeOff    *timeoff.Service
	Notify     *notify.Store
	AdminEmail string
	Now        func() time.Time
	Push       func([]notify.Note)
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// Now is the service's clock.
func (s *Service) Now() time.Time { return s.d.Now() }

const selectChoices = `SELECT c.id, c.title, c.place, c.note, c.zone, c.minutes, c.starts, c.closes_at, c.private, COALESCE(c.workspace_id, 0), COALESCE(w.name, ''),
		COALESCE(c.author_id, 0), COALESCE(NULLIF(u.name, ''), u.email, ''), c.author_left, c.closed_at IS NOT NULL, c.chosen, COALESCE(a.event_id, ''), p.user_id IS NOT NULL, COALESCE(p.answers, ''),
		(SELECT count(*) FROM time_choice_people x WHERE x.choice_id = c.id), (SELECT count(*) FROM time_choice_people x WHERE x.choice_id = c.id AND x.answers <> '')
	FROM time_choices c LEFT JOIN workspaces w ON w.id = c.workspace_id LEFT JOIN users u ON u.id = c.author_id
		LEFT JOIN time_choice_people p ON p.choice_id = c.id AND p.user_id = ?1
		LEFT JOIN team_event_access a ON a.event_id = c.event_id AND a.user_id = ?1
	WHERE EXISTS (SELECT 1 FROM time_choice_access t WHERE t.choice_id = c.id AND t.user_id = ?1) `

func (s *Service) member(ctx context.Context, q teamevents.Querier, u auth.User) error {
	found, err := s.d.Events.Eligible(ctx, q, 0, []int64{u.ID})
	if err != nil {
		return err
	}
	if u.External || len(found) == 0 {
		return pages.ErrNotFound
	}
	return nil
}

func (s *Service) load(ctx context.Context, q teamevents.Querier, u auth.User, now time.Time, where string, args ...any) ([]Choice, error) {
	if err := s.member(ctx, q, u); err != nil {
		return nil, err
	}
	rows, err := q.QueryContext(ctx, selectChoices+where, append([]any{u.ID}, args...)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Choice{}
	for rows.Next() {
		c := Choice{State: Open}
		var starts, mine string
		var closes int64
		var closed, authorLeft bool
		if err := rows.Scan(&c.ID, &c.Title, &c.Place, &c.Note, &c.Zone, &c.Minutes, &starts, &closes, &c.Private, &c.WorkspaceID, &c.WorkspaceName,
			&c.authorID, &c.Author, &authorLeft, &closed, &c.Chosen, &c.EventID, &c.Asked, &mine, &c.Total, &c.Answered); err != nil {
			return nil, err
		}
		var at []int64
		if err := json.Unmarshal([]byte(starts), &at); err != nil {
			log.Printf("question %s left out: %v", c.ID, err)
			continue
		}
		words := split(mine, len(at))
		for i, unix := range at {
			start := time.Unix(unix, 0).UTC()
			end := start.Add(time.Duration(c.Minutes) * time.Minute)
			c.Slots = append(c.Slots, Slot{N: i + 1, Start: start, End: end, Mine: words[i], Over: !now.Before(start)})
		}
		c.Closes = time.Unix(closes, 0).UTC()
		c.CanDecide = u.IsAdmin || c.authorID == u.ID && !authorLeft
		switch {
		case c.Chosen != 0:
			c.State = Decided
		case closed || !now.Before(c.Closes):
			c.State = Closed
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func split(answers string, n int) []string {
	out := make([]string, n)
	copy(out, strings.Split(answers, ","))
	return out
}

func (s *Service) one(ctx context.Context, q teamevents.Querier, u auth.User, id string, now time.Time) (Choice, error) {
	list, err := s.load(ctx, q, u, now, `AND c.id = ?2`, id)
	if err == nil && len(list) == 0 {
		err = pages.ErrNotFound
	}
	if err != nil {
		return Choice{}, err
	}
	return list[0], nil
}

// List returns the questions u asked or was asked, the open ones first and those that close soonest at the top. More tells
// that there are others after the last one.
func (s *Service) List(ctx context.Context, u auth.User) (out []Choice, more bool, err error) {
	now := s.d.Now()
	out, err = s.load(ctx, s.d.DB, u, now, `ORDER BY c.closed_at IS NULL AND c.closes_at > ?2 DESC, CASE WHEN c.closed_at IS NULL AND c.closes_at > ?2 THEN c.closes_at END,
		c.created_at DESC, c.id LIMIT ?3`, now.Unix(), MaxListed+1)
	if len(out) > MaxListed {
		return out[:MaxListed], true, err
	}
	return out, false, err
}

// Get returns a question with everyone's answers and, while it is open, the marks the reader may see.
func (s *Service) Get(ctx context.Context, u auth.User, id string) (Choice, error) {
	c, err := s.one(ctx, s.d.DB, u, id, s.d.Now())
	if err != nil {
		return Choice{}, err
	}
	if c.People, err = s.people(ctx, c); err != nil {
		return Choice{}, err
	}
	c.count()
	if c.State == Open {
		err = s.mark(ctx, u, &c)
	}
	return c, err
}

func (c *Choice) count() {
	c.Total, c.Answered = len(c.People), 0
	for _, p := range c.People {
		if slices.ContainsFunc(p.Answers, func(a string) bool { return a != "" }) {
			c.Answered++
		}
		for i, a := range p.Answers {
			switch a {
			case Yes:
				c.Slots[i].Yes++
			case Maybe:
				c.Slots[i].Maybe++
			case No:
				c.Slots[i].No++
			}
		}
	}
}

func (s *Service) people(ctx context.Context, c Choice) ([]Person, error) {
	list, err := s.asked(ctx, c)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(list))
	for i, p := range list {
		ids[i] = p.ID
	}
	now, err := s.d.Events.Eligible(ctx, s.d.DB, c.WorkspaceID, ids)
	return slices.DeleteFunc(list, func(p Person) bool { return !slices.Contains(now, p.ID) }), err
}

func (s *Service) asked(ctx context.Context, c Choice) ([]Person, error) {
	rows, err := s.d.DB.QueryContext(ctx, `SELECT m.id, COALESCE(NULLIF(m.name, ''), m.email), m.email, p.answers FROM time_choice_people p JOIN users m ON m.id = p.user_id
		WHERE p.choice_id = ? ORDER BY 2, 3`, c.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Person{}
	for rows.Next() {
		var p Person
		var words string
		if err := rows.Scan(&p.ID, &p.Name, &p.Email, &words); err != nil {
			return nil, err
		}
		p.Answers = split(words, len(c.Slots))
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Service) mark(ctx context.Context, u auth.User, c *Choice) error {
	var ids []int64
	if c.Asked {
		ids = append(ids, u.ID)
	}
	if c.CanDecide {
		for _, p := range c.People {
			ids = append(ids, p.ID)
		}
	}
	for i := range c.Slots {
		slot := &c.Slots[i]
		if slot.Over {
			continue
		}
		away, err := s.d.TimeOff.AwayAt(ctx, nil, ids, slot.Start, slot.End)
		if err != nil {
			return err
		}
		if c.CanDecide {
			for j := range c.People {
				if len(away[c.People[j].ID]) > 0 {
					c.People[j].Away = append(c.People[j].Away, slot.N)
				}
			}
		}
		if !c.Asked {
			continue
		}
		if len(away[u.ID]) > 0 {
			slot.Taken = Away
			continue
		}
		spans, _, err := s.d.Events.Busy(ctx, s.d.DB, u.ID, slot.Start, slot.End)
		if err != nil {
			return err
		}
		switch {
		case slices.ContainsFunc(spans, func(x teamevents.Span) bool { return !x.Unknown }):
			slot.Taken = Busy
		case len(spans) > 0:
			slot.Taken = Unknown
		}
	}
	return nil
}
