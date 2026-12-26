package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

const (
	remindersDesc = "List your user's own open reminders, the next one first. Reminders are private: nobody else, the page's owner included, can learn of them. lost: true means the page can no longer be opened; only the note is left then."
	remindDesc    = "Remind your user about a page, or a comment on it, at a time: page_id and at, with an optional ref and note. It arrives in their notifications and on their phone. With id instead of page_id it changes at or note of an open reminder, or drops it with delete: true. At most 200 open reminders, up to five years ahead. Nobody else can see them."
)

type RemindersIn struct{}

type ReminderOut struct {
	ID        int64  `json:"id"`
	At        string `json:"at" jsonschema:"RFC 3339 time"`
	Note      string `json:"note,omitempty"`
	PageID    string `json:"page_id,omitempty"`
	PageTitle string `json:"page_title,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Lost      bool   `json:"lost,omitempty"`
}

type RemindersOut struct {
	Reminders []ReminderOut `json:"reminders"`
}

type RemindIn struct {
	PageID string  `json:"page_id,omitempty" jsonschema:"page to be reminded of; leave out with id"`
	Ref    string  `json:"ref,omitempty" jsonschema:"a comment on the page: c and a page comment id, t and a live comment id, or f and an attachment id"`
	At     string  `json:"at,omitempty" jsonschema:"RFC 3339 time with an offset, such as 2027-01-04T09:00:00+07:00; ask the user for their time zone when you do not know it"`
	Note   *string `json:"note,omitempty" jsonschema:"the user's own words, up to 300 characters"`
	ID     int64   `json:"id,omitempty" jsonschema:"an open reminder to change or delete, from reminders"`
	Delete bool    `json:"delete,omitempty"`
}

func (h *handler) addReminderTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "reminders", Description: remindersDesc}, h.reminders)
	mcp.AddTool(srv, &mcp.Tool{Name: "remind", Description: remindDesc}, h.remind)
}

func (h *handler) reminders(ctx context.Context, req *mcp.CallToolRequest, _ RemindersIn) (*mcp.CallToolResult, RemindersOut, error) {
	out := RemindersOut{Reminders: []ReminderOut{}}
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, out, toolErr("reminders", err)
	}
	list, err := h.notes.Reminders(ctx, h.svc, u.ID)
	if err != nil {
		return nil, out, toolErr("reminders", err)
	}
	for _, r := range list {
		out.Reminders = append(out.Reminders, ReminderOut{r.ID, rfc3339(r.At), r.Note, r.PageID, r.PageTitle, r.Ref, r.Lost})
	}
	return nil, out, nil
}

func (h *handler) remind(ctx context.Context, req *mcp.CallToolRequest, in RemindIn) (*mcp.CallToolResult, RemindersOut, error) {
	u, err := h.user(ctx, req)
	if err == nil {
		err = h.setReminder(ctx, u.ID, in)
	}
	if errors.Is(err, notify.ErrNoReminder) {
		return nil, RemindersOut{}, errors.New("not found: no open reminder of this user has that id; it may have been sent")
	}
	if err != nil {
		return nil, RemindersOut{}, toolErr("remind", err)
	}
	return h.reminders(ctx, req, RemindersIn{})
}

func (h *handler) setReminder(ctx context.Context, userID int64, in RemindIn) error {
	if (in.ID == 0) == (in.PageID == "") || in.Delete && in.ID == 0 {
		return fmt.Errorf("%w: give page_id and at for a new reminder, or id to change or delete one", pages.ErrInvalid)
	}
	if in.Delete {
		return h.notes.DeleteReminder(ctx, userID, in.ID)
	}
	var at time.Time
	if in.At != "" || in.ID == 0 {
		var err error
		if at, err = time.Parse(time.RFC3339, in.At); err != nil {
			return fmt.Errorf("%w: at must be an RFC 3339 time with an offset", pages.ErrInvalid)
		}
	}
	if in.ID != 0 {
		var due *time.Time
		if in.At != "" {
			due = &at
		}
		return h.notes.SetReminder(ctx, userID, in.ID, due, in.Note)
	}
	r := notify.Reminder{PageID: in.PageID, Ref: in.Ref, At: at}
	if in.Note != nil {
		r.Note = *in.Note
	}
	_, err := h.notes.AddReminder(ctx, h.svc, userID, r)
	return err
}
