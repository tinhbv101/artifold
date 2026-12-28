package goals

import (
	"cmp"
	"context"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// SourceJSON is where a bound number comes from, for those who can open the page.
type SourceJSON struct {
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	Kind      string `json:"kind" jsonschema:"sheet, db or tasks"`
	Cell      string `json:"cell,omitempty"`
	Agg       string `json:"agg,omitempty"`
	Column    string `json:"column,omitempty"`
	View      string `json:"view,omitempty"`
}

// ResultJSON is a Result as the JSON API and MCP give it.
type ResultJSON struct {
	ID        string      `json:"id"`
	Title     string      `json:"title"`
	Unit      string      `json:"unit,omitempty"`
	Start     float64     `json:"start"`
	Target    float64     `json:"target"`
	Value     *float64    `json:"value" jsonschema:"null while there is no number"`
	Progress  *int        `json:"progress" jsonschema:"whole percent from 0 to 100; null when the number cannot be shown"`
	FromPage  bool        `json:"from_page" jsonschema:"the number is taken from a page and cannot be typed"`
	State     string      `json:"state,omitempty" jsonschema:"why a number from a page is missing: none (no number there), too_large, cell_gone, column_gone, view_gone, filter_gone (what the view filters by), unreadable, stopped (the binder can no longer open the page or see the goal); with slow the page is too heavy or the server too busy and value is the last one, from read_at"`
	Kept      bool        `json:"kept,omitempty" jsonschema:"the quarter ended with this number, which no longer depends on the page or on binder"`
	Binder    string      `json:"binder,omitempty" jsonschema:"whose access reads the page"`
	Source    *SourceJSON `json:"source,omitempty" jsonschema:"only when your user can open the page"`
	ReadAt    string      `json:"read_at,omitempty"`
	Points    []Point     `json:"points,omitempty" jsonschema:"one number a day; only when one goal is read"`
	CanUnbind bool        `json:"can_unbind,omitempty"`
}

// CheckInJSON is a CheckIn as the JSON API and MCP give it.
type CheckInJSON struct {
	Status string `json:"status" jsonschema:"on_track, at_risk or off_track"`
	Note   string `json:"note,omitempty"`
	Author string `json:"author,omitempty"`
	At     string `json:"at"`
}

// JSON is a Goal as the JSON API and MCP give it.
type JSON struct {
	ID            string        `json:"id"`
	Title         string        `json:"title"`
	Note          string        `json:"note,omitempty"`
	Quarter       string        `json:"quarter"`
	Closed        bool          `json:"closed" jsonschema:"the quarter is over and the numbers no longer change"`
	ReopenedUntil string        `json:"reopened_until,omitempty" jsonschema:"the quarter is over, but typed numbers can be changed until then"`
	CanReopen     bool          `json:"can_reopen,omitempty"`
	WorkspaceID   int64         `json:"workspace_id,omitempty"`
	Workspace     string        `json:"workspace,omitempty"`
	Owner         string        `json:"owner,omitempty"`
	OwnerEmail    string        `json:"owner_email,omitempty"`
	Author        string        `json:"author,omitempty"`
	Progress      *int          `json:"progress" jsonschema:"mean of the results that have a number; null when none has"`
	LeftOut       int           `json:"left_out,omitempty" jsonschema:"results left out of progress because their number cannot be shown"`
	Status        string        `json:"status,omitempty" jsonschema:"of the latest check-in"`
	Results       []ResultJSON  `json:"results"`
	CheckIns      []CheckInJSON `json:"checkins,omitempty" jsonschema:"the newest first; only when one goal is read"`
	MoreCheckIns  bool          `json:"more_checkins,omitempty"`
	CanEdit       bool          `json:"can_edit"`
	URL           string        `json:"url"`
}

// JSON renders the goal; its link starts with origin.
func (g Goal) JSON(origin string) JSON {
	out := JSON{ID: g.ID, Title: g.Title, Note: g.Note, Quarter: g.Quarter, Closed: g.Closed, CanReopen: g.CanReopen, WorkspaceID: g.WorkspaceID, Workspace: g.WorkspaceName, Owner: g.Owner.Name, OwnerEmail: g.Owner.Email,
		Author: g.Author, Progress: g.Progress, LeftOut: g.LeftOut, Results: []ResultJSON{}, MoreCheckIns: g.MoreCheckIns, CanEdit: g.CanEdit, URL: origin + g.Path()}
	if !g.ReopenedUntil.IsZero() {
		out.ReopenedUntil = g.ReopenedUntil.Format(time.RFC3339)
	}
	if g.Latest != nil {
		out.Status = g.Latest.Status
	}
	for _, r := range g.Results {
		x := ResultJSON{ID: r.ID, Title: r.Title, Unit: r.Unit, Start: r.Start, Target: r.Target, Value: r.Value, Progress: r.Percent(), FromPage: r.Bound, State: r.State, Binder: r.Binder, Points: r.Points, CanUnbind: r.CanUnbind, Kept: r.Kept}
		if !r.ReadAt.IsZero() {
			x.ReadAt = r.ReadAt.Format(time.RFC3339)
		}
		if r.PageID != "" {
			x.Source = &SourceJSON{r.PageID, r.PageTitle, r.Place.Kind, r.Place.Address(), r.Place.Agg, r.Place.ColumnName, r.Place.ViewName}
		}
		out.Results = append(out.Results, x)
	}
	for _, c := range g.CheckIns {
		out.CheckIns = append(out.CheckIns, CheckInJSON{c.Status, c.Note, c.Author, c.At.Format(time.RFC3339)})
	}
	return out
}

// ListJSON is a Listing as the JSON API and MCP give it.
type ListJSON struct {
	Quarter  string `json:"quarter"`
	Items    []JSON `json:"items"`
	Partial  bool   `json:"partial" jsonschema:"true when there are more goals"`
	Reminder bool   `json:"reminder" jsonschema:"your user gets a weekly reminder about the goals they are in charge of"`
}

// Listing is List for the JSON API and MCP.
func (s *Service) Listing(ctx context.Context, u auth.User, origin string, q Query) (ListJSON, error) {
	l, err := s.List(ctx, u, q)
	if err != nil {
		return ListJSON{}, err
	}
	out := ListJSON{Quarter: l.Quarter, Items: make([]JSON, len(l.Goals)), Partial: l.Partial}
	for i, g := range l.Goals {
		out.Items[i] = g.JSON(origin)
	}
	out.Reminder, err = s.Reminder(ctx, u)
	return out, err
}

// ResultBody is what the JSON API and MCP take to add or change a key result; fields left out keep their value.
type ResultBody struct {
	Title  *string  `json:"title,omitempty"`
	Unit   *string  `json:"unit,omitempty" jsonschema:"short, such as % or people"`
	Start  *float64 `json:"start,omitempty" jsonschema:"the number at the beginning; 0 when left out of a new result"`
	Target *float64 `json:"target,omitempty" jsonschema:"the number to reach, which may be below start"`
	Value  *float64 `json:"value,omitempty" jsonschema:"the number now, unless it is taken from a page"`
}

func (b ResultBody) input() (in ResultInput, err error) {
	if b.Target == nil {
		return in, i18n.Wrap(pages.ErrInvalid, "kết quả cần có số cần đạt")
	}
	set(&in.Title, b.Title)
	set(&in.Unit, b.Unit)
	set(&in.Start, b.Start)
	set(&in.Target, b.Target)
	in.Value = b.Value
	return in, nil
}

// Body is what the JSON API and MCP take to add or change a goal; fields left out keep their value.
type Body struct {
	Title       *string `json:"title,omitempty"`
	Note        *string `json:"note,omitempty" jsonschema:"plain text"`
	WorkspaceID *int64  `json:"workspace_id,omitempty" jsonschema:"a workspace your user belongs to, whose members see the goal; 0 for the whole team"`
	Owner       *string `json:"owner,omitempty" jsonschema:"e-mail address of the member in charge; your user when left out of a new goal"`
}

func (s *Service) owner(ctx context.Context, email *string) (*int64, error) {
	if email == nil {
		return nil, nil
	}
	id, err := s.personID(ctx, *email)
	return &id, err
}

// CreateFrom is Create for the JSON API and MCP; without a quarter it is the running one.
func (s *Service) CreateFrom(ctx context.Context, u auth.User, quarter string, b Body, results []ResultBody) (Goal, error) {
	if u.External {
		return Goal{}, pages.ErrNotFound
	}
	owner, err := s.owner(ctx, b.Owner)
	if err != nil {
		return Goal{}, err
	}
	in := Input{Quarter: cmp.Or(quarter, s.Quarter())}
	set(&in.Title, b.Title)
	set(&in.Note, b.Note)
	set(&in.Workspace, b.WorkspaceID)
	set(&in.Owner, owner)
	for _, r := range results {
		one, err := r.input()
		if err != nil {
			return Goal{}, err
		}
		in.Results = append(in.Results, one)
	}
	return s.Create(ctx, u, in)
}

// UpdateFrom is Update for the JSON API and MCP.
func (s *Service) UpdateFrom(ctx context.Context, u auth.User, id string, b Body, confirm string) (Goal, error) {
	if _, err := s.find(ctx, s.d.DB, u, id); err != nil {
		return Goal{}, err
	}
	owner, err := s.owner(ctx, b.Owner)
	if err != nil {
		return Goal{}, err
	}
	return s.Update(ctx, u, id, Patch{Title: b.Title, Note: b.Note, Workspace: b.WorkspaceID, Owner: owner, Confirm: confirm})
}

// AddResultFrom is AddResult for the JSON API and MCP.
func (s *Service) AddResultFrom(ctx context.Context, u auth.User, goal string, b ResultBody) (Goal, error) {
	if _, err := s.find(ctx, s.d.DB, u, goal); err != nil {
		return Goal{}, err
	}
	in, err := b.input()
	if err != nil {
		return Goal{}, err
	}
	return s.AddResult(ctx, u, goal, in)
}

// SetResultFrom is SetResult for the JSON API and MCP.
func (s *Service) SetResultFrom(ctx context.Context, u auth.User, goal, id string, b ResultBody) (Goal, error) {
	return s.SetResult(ctx, u, goal, id, ResultPatch{b.Title, b.Unit, b.Start, b.Target, b.Value})
}
