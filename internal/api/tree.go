package api

import (
	"fmt"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func (a api) setParent(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		ParentID *string `json:"parent_id"`
		Position *int    `json:"position"`
		Confirm  string  `json:"confirm"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	if in.ParentID == nil {
		return 0, nil, fmt.Errorf("%w: parent_id is required; use \"\" for the top level", pages.ErrInvalid)
	}
	position := -1
	if in.Position != nil {
		position = *in.Position
	}
	return http.StatusNoContent, nil, a.d.Pages.SetParent(r.Context(), u, r.PathValue("id"), *in.ParentID, position, in.Confirm)
}

func (a api) setInherit(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Inherit bool   `json:"inherit"`
		Confirm string `json:"confirm"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.SetInherit(r.Context(), u, r.PathValue("id"), in.Inherit, in.Confirm)
}

type treeNodeJSON struct {
	ID            string  `json:"id"`
	Title         string  `json:"title"`
	ParentID      *string `json:"parent_id"`
	Depth         int     `json:"depth"`
	Position      int     `json:"position"`
	InheritAccess bool    `json:"inherit_access"`
	HasChildren   bool    `json:"has_children"`
	Kind          string  `json:"kind,omitempty"`
	Role          string  `json:"role"`
}

func (a api) pageTree(r *http.Request, u auth.User) (int, any, error) {
	var ws int64
	if v := r.URL.Query().Get("workspace"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			return 0, nil, fmt.Errorf("%w: workspace %q", pages.ErrInvalid, v)
		}
		ws = n
	}
	nodes, err := a.d.Pages.PageTree(r.Context(), u, ws, r.URL.Query().Get("root"))
	if err != nil {
		return 0, nil, err
	}
	out := make([]treeNodeJSON, 0, len(nodes))
	for _, n := range nodes {
		p := n.Page
		node := treeNodeJSON{ID: p.ID, Title: p.Title, Depth: n.Depth, Position: p.Position, InheritAccess: p.InheritAccess,
			HasChildren: n.HasChildren, Kind: p.LiveKind, Role: wireRoles[p.MyRole]}
		if p.ParentID != "" {
			node.ParentID = &p.ParentID
		}
		out = append(out, node)
	}
	return http.StatusOK, map[string]any{"nodes": out}, nil
}

func (a api) breadcrumb(r *http.Request, u auth.User) (int, any, error) {
	crumbs, err := a.d.Pages.Breadcrumb(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	type crumbJSON struct {
		ID     string `json:"id,omitempty"`
		Title  string `json:"title,omitempty"`
		Hidden bool   `json:"hidden,omitempty"`
	}
	out := make([]crumbJSON, 0, len(crumbs))
	for _, c := range crumbs {
		out = append(out, crumbJSON{c.ID, c.Title, c.Hidden})
	}
	return http.StatusOK, map[string]any{"ancestors": out}, nil
}
