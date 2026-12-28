package timeoff

import (
	"cmp"
	"context"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// JSON is an entry as the API and the MCP tools give it.
type JSON struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Email   string `json:"email"`
	From    string `json:"from"`
	To      string `json:"to"`
	Part    string `json:"part" jsonschema:"whole, morning or afternoon, the same for each of the days"`
	CanEdit bool   `json:"can_edit"`
}

// HolidayJSON is a holiday of the team as the API and the MCP tools give it.
type HolidayJSON struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	From string `json:"from"`
	To   string `json:"to"`
}

// Listing is a list as the API and the MCP tools give it.
type Listing struct {
	Items    []JSON        `json:"items"`
	Holidays []HolidayJSON `json:"holidays"`
	Partial  bool          `json:"partial" jsonschema:"true when there are more entries than these"`
}

// Body is what the API and the MCP tools take to add or change an entry.
type Body struct {
	Person string `json:"person,omitempty" jsonschema:"when adding: the e-mail address of the person, for an administrator who enters someone else's days"`
	From   string `json:"from,omitempty" jsonschema:"first day, YYYY-MM-DD"`
	To     string `json:"to,omitempty" jsonschema:"last day, YYYY-MM-DD"`
	Part   string `json:"part,omitempty" jsonschema:"whole (the default), morning or afternoon; it holds for each of the days"`
}

// JSON gives the entry in the shape of the API.
func (e Entry) JSON() JSON {
	return JSON{e.ID, e.Name, e.Email, e.From, e.To, e.Part.String(), e.CanEdit}
}

func (s *Service) byEmail(ctx context.Context, left bool, email string) (Person, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	found, err := s.people(ctx, s.d.DB, left, ` AND m.email = ?3`, email)
	if err == nil && len(found) == 0 {
		err = i18n.Wrap(pages.ErrInvalid, "không có thành viên nào dùng email {0}", email)
	}
	if err != nil {
		return Person{}, err
	}
	return found[0], nil
}

// Listing lists days away and holidays from a day on, today when empty; person narrows it to one member's e-mail address, or for an administrator to that of someone who left.
func (s *Service) Listing(ctx context.Context, u auth.User, from, to, person string) (Listing, error) {
	if err := s.member(ctx, s.d.DB, u); err != nil {
		return Listing{}, err
	}
	q := Query{From: cmp.Or(from, s.Today()), To: to}
	if person != "" {
		p, err := s.byEmail(ctx, u.IsAdmin, person)
		if err != nil {
			return Listing{}, err
		}
		q.Person = p.ID
	}
	list, more, err := s.List(ctx, u, q)
	if err != nil {
		return Listing{}, err
	}
	holidays, err := s.Holidays(ctx, u, q.From, q.To)
	out := Listing{Items: make([]JSON, 0, len(list)), Holidays: make([]HolidayJSON, 0, len(holidays)), Partial: more}
	for _, e := range list {
		out.Items = append(out.Items, e.JSON())
	}
	for _, h := range holidays {
		out.Holidays = append(out.Holidays, HolidayJSON{h.ID, h.Name, h.From, h.To})
	}
	return out, err
}

// SaveFrom is Save for the API and the MCP tools; id is 0 to add.
func (s *Service) SaveFrom(ctx context.Context, u auth.User, id int64, b Body) (Entry, error) {
	if err := s.member(ctx, s.d.DB, u); err != nil {
		return Entry{}, err
	}
	in := Input{ID: id, From: b.From, To: b.To}
	if id == 0 || b.Part != "" {
		part, err := ParsePart(b.Part)
		if err != nil {
			return Entry{}, err
		}
		in.Part = part
	}
	if b.Person != "" && id == 0 {
		p, err := s.byEmail(ctx, false, b.Person)
		if err != nil {
			return Entry{}, err
		}
		in.Person = p.ID
	}
	return s.Save(ctx, u, in)
}
