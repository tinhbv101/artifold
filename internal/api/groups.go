package api

import (
	"net/http"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func (a api) listGroups(r *http.Request, _ auth.User) (int, any, error) {
	gs, err := a.d.Pages.Groups(r.Context())
	if err != nil {
		return 0, nil, err
	}
	type groupJSON struct {
		ID      int64  `json:"id"`
		Name    string `json:"name"`
		Members int    `json:"members"`
	}
	out := make([]groupJSON, 0, len(gs))
	for _, g := range gs {
		out = append(out, groupJSON{g.ID, g.Name, len(g.Members)})
	}
	return http.StatusOK, map[string]any{"groups": out}, nil
}

func (a api) listWorkspaces(r *http.Request, u auth.User) (int, any, error) {
	ws, err := a.d.Pages.Workspaces(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	type workspaceJSON struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	}
	out := make([]workspaceJSON, 0, len(ws))
	for _, w := range ws {
		out = append(out, workspaceJSON{w.ID, w.Name})
	}
	return http.StatusOK, map[string]any{"workspaces": out}, nil
}

func (a api) setGroupShare(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		GroupID int64 `json:"group_id"`
		Role    string
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	role, err := parseRole(in.Role, true)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.SetGroupShare(r.Context(), u, r.PathValue("id"), in.GroupID, role)
}

func (a api) moveWorkspace(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		WorkspaceID int64  `json:"workspace_id"`
		Confirm     string `json:"confirm"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.MoveToWorkspace(r.Context(), u, r.PathValue("id"), in.WorkspaceID, in.Confirm)
}

type groupShareJSON struct {
	GroupID int64  `json:"group_id"`
	Name    string `json:"name"`
	Role    string `json:"role"`
}

func groupSharesJSON(gs []pages.GroupShare) []groupShareJSON {
	out := make([]groupShareJSON, 0, len(gs))
	for _, g := range gs {
		out = append(out, groupShareJSON{g.GroupID, g.Name, wireRoles[g.Role]})
	}
	return out
}

func optID(id int64) *int64 {
	if id == 0 {
		return nil
	}
	return &id
}
