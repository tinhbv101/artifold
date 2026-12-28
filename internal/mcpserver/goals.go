package mcpserver

import (
	"context"
	"errors"
	"fmt"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/auth"
	"teampages/internal/goals"
	"teampages/internal/pages"
)

const (
	goalsDesc = "Read the goals of a quarter (the running one when left out) with their key results and progress, or by id one goal with its check-ins and the daily numbers of its results." +
		" A result with from_page takes its number from a page, read with the access of binder; source tells which page only when your user can open it. When the binder can no longer open it, state is stopped and there is no number for anyone; other states tell what is gone from the page. A result with kept took its number from a page until its quarter ended and shows it for good."
	goalWriteDesc = "Change goals. action: add (title, results with 1 to 10 key results, and optionally quarter, note, workspace_id, owner), edit (id and the fields to change), delete (id)," +
		" add_result (id, result), edit_result (id, result_id, result; its value is the number now), delete_result (id, result_id), bind (id, result_id, source), unbind (id, result_id), check_in (id, status, checkin_note), reopen (id), remind (remind)." +
		" The author, the person in charge and administrators who see the goal may change it; nothing but delete and reopen works once the quarter is over. reopen is for the author and administrators: typed numbers, texts and check-ins can then be changed for 24 hours; results, start and target stay, and so do numbers from pages unless unbound." +
		" bind takes the number from a cell, a database or a board from then on, with your user's access, and shows it to everyone who sees the goal, also to people who cannot open the page: they keep it when the quarter ends. It asks first, and so do reopen and an edit that shows such a number to more people. Ask your user, never answer for them." +
		" Returns the goal as saved, or nothing after deleting and remind."
)

type GoalsIn struct {
	ID          string `json:"id,omitempty" jsonschema:"one goal, in full; the other fields are then not used"`
	Quarter     string `json:"quarter,omitempty" jsonschema:"such as 2027-Q1; the running quarter when left out"`
	WorkspaceID int64  `json:"workspace_id,omitempty" jsonschema:"only goals of this workspace"`
	Mine        bool   `json:"mine,omitempty" jsonschema:"only goals your user is in charge of"`
}

type GoalWriteIn struct {
	Action   string `json:"action" jsonschema:"add, edit, delete, add_result, edit_result, delete_result, bind, unbind, check_in, reopen or remind"`
	ID       string `json:"id,omitempty"`
	ResultID string `json:"result_id,omitempty"`
	goals.Body
	Quarter     string             `json:"quarter,omitempty" jsonschema:"for add, such as 2027-Q1; it cannot change later"`
	Results     []goals.ResultBody `json:"results,omitempty" jsonschema:"for add"`
	Result      *goals.ResultBody  `json:"result,omitempty"`
	Source      *goals.Source      `json:"source,omitempty"`
	Status      string             `json:"status,omitempty" jsonschema:"on_track, at_risk or off_track"`
	CheckInNote string             `json:"checkin_note,omitempty"`
	Remind      *bool              `json:"remind,omitempty" jsonschema:"a weekly notice to your user about the goals they are in charge of"`
	Confirm     string             `json:"confirm,omitempty" jsonschema:"the code from a needs confirm answer, once your user agreed"`
}

// WithGoals turns on goals and goal_write.
func WithGoals(s *goals.Service) Option { return func(h *handler) { h.goals = s } }

func (h *handler) addGoalTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "goals", Description: goalsDesc}, h.goalsRead)
	mcp.AddTool(srv, &mcp.Tool{Name: "goal_write", Description: goalWriteDesc}, h.goalWrite)
}

func (h *handler) goalOut(g goals.Goal) goals.ListJSON {
	return goals.ListJSON{Quarter: g.Quarter, Items: []goals.JSON{g.JSON(h.appOrigin)}}
}

func (h *handler) goalsRead(ctx context.Context, req *mcp.CallToolRequest, in GoalsIn) (*mcp.CallToolResult, goals.ListJSON, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, goals.ListJSON{}, toolErr("goals", err)
	}
	var out goals.ListJSON
	if in.ID == "" {
		out, err = h.goals.Listing(ctx, u, h.appOrigin, goals.Query{Quarter: in.Quarter, Workspace: in.WorkspaceID, Mine: in.Mine})
	} else {
		var g goals.Goal
		g, err = h.goals.Get(ctx, u, in.ID)
		out = h.goalOut(g)
		if err == nil {
			out.Reminder, err = h.goals.Reminder(ctx, u)
		}
	}
	if err != nil {
		return nil, goals.ListJSON{}, toolErr("goals", err)
	}
	return nil, out, nil
}

func (h *handler) goalWrite(ctx context.Context, req *mcp.CallToolRequest, in GoalWriteIn) (*mcp.CallToolResult, goals.ListJSON, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, goals.ListJSON{}, toolErr("goal_write", err)
	}
	reminder, err := h.goals.Reminder(ctx, u)
	if err != nil {
		return nil, goals.ListJSON{}, toolErr("goal_write", err)
	}
	out, err := h.changeGoal(ctx, u, in)
	if in.Action != "remind" {
		out.Reminder = reminder
	}
	var ask *goals.AskError
	switch {
	case errors.As(err, &ask):
		return nil, goals.ListJSON{}, fmt.Errorf("needs confirm: %s; tell the user, and if they agree call again with confirm: %q", ask.Text(u.Lang), ask.Hash)
	case errors.Is(err, pages.ErrForbidden):
		return nil, goals.ListJSON{}, errors.New("forbidden: only the author, the person in charge or an administrator changes a goal, and only the author or an administrator reopens it; besides them the person who bound a number may unbind it")
	case err != nil:
		return nil, goals.ListJSON{}, toolErr("goal_write", err)
	}
	return nil, out, nil
}

func (h *handler) changeGoal(ctx context.Context, u auth.User, in GoalWriteIn) (goals.ListJSON, error) {
	none := goals.ListJSON{Items: []goals.JSON{}}
	need := func(what string) (goals.ListJSON, error) {
		return none, fmt.Errorf("%w: %s needs %s", pages.ErrInvalid, in.Action, what)
	}
	var g goals.Goal
	var err error
	switch in.Action {
	case "add":
		g, err = h.goals.CreateFrom(ctx, u, in.Quarter, in.Body, in.Results)
	case "edit":
		g, err = h.goals.UpdateFrom(ctx, u, in.ID, in.Body, in.Confirm)
	case "delete":
		return none, h.goals.Delete(ctx, u, in.ID)
	case "add_result", "edit_result":
		if in.Result == nil {
			return need("result")
		}
		if in.Action == "add_result" {
			g, err = h.goals.AddResultFrom(ctx, u, in.ID, *in.Result)
		} else {
			g, err = h.goals.SetResultFrom(ctx, u, in.ID, in.ResultID, *in.Result)
		}
	case "delete_result":
		if err = h.goals.DeleteResult(ctx, u, in.ID, in.ResultID); err == nil {
			g, err = h.goals.Get(ctx, u, in.ID)
		}
	case "bind":
		if in.Source == nil {
			return need("source")
		}
		g, err = h.goals.Bind(ctx, u, in.ID, in.ResultID, *in.Source, in.Confirm)
	case "unbind":
		g, err = h.goals.Unbind(ctx, u, in.ID, in.ResultID)
	case "reopen":
		g, err = h.goals.Reopen(ctx, u, in.ID, in.Confirm)
	case "check_in":
		g, err = h.goals.CheckIn(ctx, u, in.ID, in.Status, in.CheckInNote)
	case "remind":
		if in.Remind == nil {
			return need("remind")
		}
		none.Reminder = *in.Remind
		return none, h.goals.SetReminder(ctx, u, *in.Remind)
	default:
		return none, fmt.Errorf("%w: unknown action %q", pages.ErrInvalid, in.Action)
	}
	return h.goalOut(g), err
}
