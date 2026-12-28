package paths

import (
	"context"
	"errors"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// JSON is a Path as the JSON API and MCP give it.
type JSON struct {
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Note        string         `json:"note,omitempty"`
	WorkspaceID int64          `json:"workspace_id,omitempty" jsonschema:"only members of this workspace see the path; left out for the whole team"`
	Workspace   string         `json:"workspace,omitempty"`
	Author      string         `json:"author,omitempty" jsonschema:"only for people on the path and those who may change it"`
	Leads       []LeadJSON     `json:"leads,omitempty" jsonschema:"people in charge next to the author, who also see everyone's progress; only when one path is read"`
	StepCount   int            `json:"step_count"`
	Version     int64          `json:"version"`
	CanEdit     bool           `json:"can_edit"`
	CanAssign   bool           `json:"can_assign" jsonschema:"the user is the author or in charge: they assign people and see progress"`
	Assigned    bool           `json:"assigned" jsonschema:"the user is on this path"`
	Due         string         `json:"due,omitempty" jsonschema:"the user's own day, YYYY-MM-DD"`
	Overdue     bool           `json:"overdue,omitempty"`
	Done        int            `json:"done" jsonschema:"steps the user has done, of those they can open"`
	Total       int            `json:"total" jsonschema:"steps the user can open"`
	Locked      int            `json:"locked,omitempty" jsonschema:"steps the user cannot open; they are not counted in total. Nothing else can be told about them"`
	Steps       []StepJSON     `json:"steps,omitempty" jsonschema:"only when one path is read"`
	People      []ProgressJSON `json:"people,omitempty" jsonschema:"only when the author or someone in charge reads one path, never with a read-only key"`
	URL         string         `json:"url"`
}

// StepJSON is a Step as the JSON API and MCP give it.
type StepJSON struct {
	ID     string `json:"id"`
	Open   bool   `json:"open" jsonschema:"false: the user cannot open this page, so only id is given"`
	PageID string `json:"page_id,omitempty"`
	Title  string `json:"title,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Note   string `json:"note,omitempty"`
	Quiz   bool   `json:"quiz,omitempty" jsonschema:"done only by passing the quiz of this form"`
	Done   bool   `json:"done"`
	Ticked bool   `json:"ticked,omitempty" jsonschema:"the user marked it as read; otherwise done comes from a read confirmation or a passed quiz"`
	URL    string `json:"url,omitempty"`
}

// LeadJSON names a person in charge.
type LeadJSON struct {
	Name  string `json:"name"`
	Email string `json:"email"`
}

// ProgressJSON is a Progress as the JSON API and MCP give it.
type ProgressJSON struct {
	Name    string   `json:"name"`
	Email   string   `json:"email"`
	Due     string   `json:"due,omitempty"`
	Overdue bool     `json:"overdue,omitempty"`
	Done    int      `json:"done" jsonschema:"since the person was assigned and the step was added or became a quiz step; what they had done before counts only once they show it"`
	Total   int      `json:"total" jsonschema:"steps that both the user and this person can open"`
	Left    []string `json:"left,omitempty" jsonschema:"steps not done yet"`
	Blocked []string `json:"blocked,omitempty" jsonschema:"steps the user can open and this person cannot"`
}

// JSON renders the path; its links start with origin.
func (p Path) JSON(origin string) JSON {
	out := JSON{ID: p.ID, Title: p.Title, Note: p.Note, WorkspaceID: p.WorkspaceID, Workspace: p.WorkspaceName, Author: p.Author, StepCount: p.StepCount, Version: p.Version, CanEdit: p.CanEdit, CanAssign: p.CanManage,
		Assigned: p.Mine, Due: p.Due, Overdue: p.Overdue, Done: p.Done, Total: p.Total, Locked: p.Locked, URL: origin + p.Path()}
	for _, x := range p.Leads {
		out.Leads = append(out.Leads, LeadJSON{x.Name, x.Email})
	}
	for _, s := range p.Steps {
		step := StepJSON{ID: s.ID, Open: s.Open, PageID: s.PageID, Title: s.Title, Kind: s.Kind, Note: s.Note, Quiz: s.Marked, Done: s.Done, Ticked: s.Ticked}
		if s.Open {
			step.URL = origin + "/a/" + s.PageID
		}
		out.Steps = append(out.Steps, step)
	}
	for _, x := range p.People {
		out.People = append(out.People, ProgressJSON{x.Name, x.Email, x.Due, x.Overdue, x.Done, x.Total, x.Left, x.Blocked})
	}
	return out
}

// Listing is a list of paths as the JSON API and MCP give it.
type Listing struct {
	Items   []JSON `json:"items"`
	Partial bool   `json:"partial" jsonschema:"true when there are more after the last one"`
}

// Body is what the JSON API and MCP take to add or change a path.
type Body struct {
	Title       *string     `json:"title,omitempty"`
	Note        *string     `json:"note,omitempty" jsonschema:"plain text"`
	WorkspaceID int64       `json:"workspace_id,omitempty" jsonschema:"only for a new path: only members of this workspace see it; 0 for the whole team"`
	Steps       []StepInput `json:"steps,omitempty" jsonschema:"the whole list in its order, at most 50: a step left out goes away with its ticks; a page can be there once"`
	Version     *int64      `json:"version,omitempty" jsonschema:"the version that was read: nothing changes when the path has changed since"`
}

// AssignBody is what the JSON API and MCP take to put people on a path.
type AssignBody struct {
	People  []string `json:"people,omitempty" jsonschema:"e-mail addresses of members who can see the path"`
	Groups  []int64  `json:"groups,omitempty" jsonschema:"ids of groups: the members they have now are put on the path; who joins later is not"`
	Due     string   `json:"due,omitempty" jsonschema:"YYYY-MM-DD, from today; they are reminded once the day before"`
	NoDue   bool     `json:"no_due,omitempty" jsonschema:"take away the day of those who are on the path already; without it an empty due keeps it"`
	Confirm bool     `json:"confirm,omitempty" jsonschema:"go on although some people cannot open some steps"`
}

// Listing is List for the JSON API and MCP.
func (s *Service) Listing(ctx context.Context, u auth.User, origin string) (Listing, error) {
	list, more, err := s.List(ctx, u)
	out := Listing{Items: make([]JSON, len(list)), Partial: more}
	for i, p := range list {
		out.Items[i] = p.JSON(origin)
	}
	return out, err
}

// CreateFrom is Create for the JSON API and MCP.
func (s *Service) CreateFrom(ctx context.Context, u auth.User, b Body) (Path, error) {
	in := Input{Workspace: b.WorkspaceID, Steps: b.Steps}
	if b.Title != nil {
		in.Title = *b.Title
	}
	if b.Note != nil {
		in.Note = *b.Note
	}
	return s.Create(ctx, u, in)
}

// UpdateFrom is Update for the JSON API and MCP.
func (s *Service) UpdateFrom(ctx context.Context, u auth.User, id string, b Body) (Path, error) {
	if b.WorkspaceID != 0 {
		return Path{}, i18n.Wrap(pages.ErrInvalid, "lộ trình đã có thì không đổi không gian được")
	}
	p, err := s.Update(ctx, u, id, Patch{Title: b.Title, Note: b.Note, Steps: b.Steps, Version: b.Version})
	if errors.Is(err, ErrStale) {
		err = i18n.Wrap(pages.ErrInvalid, "lộ trình vừa được thay đổi, hãy đọc lại rồi thử lần nữa")
	}
	return p, err
}

// AssignFrom is Assign for the JSON API and MCP.
func (s *Service) AssignFrom(ctx context.Context, u auth.User, id string, b AssignBody) (Assigned, error) {
	people, err := s.ids(ctx, u, b.People, MaxPeople)
	if err != nil {
		return Assigned{Blocked: []Blocked{}}, err
	}
	return s.Assign(ctx, u, id, AssignInput{People: people, Groups: b.Groups, Due: b.Due, NoDue: b.NoDue, Confirm: b.Confirm})
}

// LeadsFrom is SetLeads for the JSON API and MCP.
func (s *Service) LeadsFrom(ctx context.Context, u auth.User, id string, emails []string) error {
	people, err := s.ids(ctx, u, emails, MaxLeads)
	if err != nil {
		return err
	}
	return s.SetLeads(ctx, u, id, people)
}

// RemoveFrom is Remove for the JSON API and MCP.
func (s *Service) RemoveFrom(ctx context.Context, u auth.User, id, email string) error {
	people, err := s.ids(ctx, u, []string{email}, 1)
	if err != nil {
		return err
	}
	return s.Remove(ctx, u, id, people[0])
}

func (s *Service) ids(ctx context.Context, u auth.User, emails []string, most int) ([]int64, error) {
	if u.External {
		return nil, pages.ErrNotFound
	}
	if len(emails) > most {
		return nil, i18n.Wrap(pages.ErrInvalid, "mỗi lần nêu tối đa {0} địa chỉ e-mail", most)
	}
	return s.d.Events.IDs(ctx, emails)
}
