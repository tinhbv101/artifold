package web

import (
	"fmt"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type treeHandlers struct{ pageHandlers }

func (h treeHandlers) routes(mux *http.ServeMux, read, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /tree", read(h.tree))
	mux.Handle("GET /a/{id}/move", read(h.moveDialog))
	mux.Handle("POST /a/{id}/parent", write(h.change(h.setParent)))
	mux.Handle("POST /a/{id}/inherit", write(h.change(h.setInherit)))
}

type treeItem struct {
	Page                       pages.Page
	Level, SetSize, PosInSet   int
	Current, Expanded, CanMove bool
	Children                   []*treeItem
}

func nestTree(nodes []pages.TreeNode, current string, uid int64) []*treeItem {
	var roots []*treeItem
	var stack []*treeItem
	for _, n := range nodes {
		it := &treeItem{Page: n.Page, Level: n.Depth + 1, Current: n.Page.ID == current, CanMove: n.Page.OwnerID == uid}
		stack = stack[:min(len(stack), n.Depth)]
		if len(stack) == 0 {
			roots = append(roots, it)
		} else {
			parent := stack[len(stack)-1]
			parent.Children = append(parent.Children, it)
		}
		stack = append(stack, it)
		if it.Current {
			for _, a := range stack {
				a.Expanded = true
			}
		}
	}
	number(roots)
	return roots
}

func number(items []*treeItem) {
	for i, it := range items {
		it.SetSize, it.PosInSet = len(items), i+1
		number(it.Children)
	}
}

func queryWorkspace(r *http.Request) (int64, error) {
	v := r.URL.Query().Get("workspace")
	if v == "" {
		return 0, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("%w: workspace %q", pages.ErrInvalid, v)
	}
	return n, nil
}

func (h treeHandlers) tree(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	ws, err := queryWorkspace(r)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	nodes, err := h.d.Pages.PageTree(r.Context(), v.User, ws, "")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Tree = nestTree(nodes, r.URL.Query().Get("current"), v.User.ID)
	render(w, "tree", "page-tree", http.StatusOK, v)
}

type moveOption struct {
	ID, Title string
	Depth     int
	Current   bool
}

func (h treeHandlers) moveDialog(w http.ResponseWriter, r *http.Request) {
	v := h.data(r, "")
	p, err := h.d.Pages.Get(r.Context(), v.User, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if p.MyRole != pages.RoleOwner {
		h.fail(w, r, pages.ErrForbidden)
		return
	}
	nodes, err := h.d.Pages.PageTree(r.Context(), v.User, 0, "")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v.Page, v.MoveOptions, v.Siblings = p, moveOptions(nodes, p), siblings(nodes, p)
	render(w, "tree", "move-dialog-body", http.StatusOK, v)
}

func moveOptions(nodes []pages.TreeNode, p pages.Page) []moveOption {
	var out []moveOption
	skipBelow := -1
	for _, n := range nodes {
		if skipBelow >= 0 && n.Depth > skipBelow {
			continue
		}
		skipBelow = -1
		if n.Page.ID == p.ID {
			skipBelow = n.Depth
			continue
		}
		if n.Page.MyRole < pages.RoleEdit || n.Page.WorkspaceID != p.WorkspaceID {
			continue
		}
		out = append(out, moveOption{ID: n.Page.ID, Title: n.Page.Title, Depth: n.Depth, Current: n.Page.ID == p.ParentID})
	}
	return out
}

func siblings(nodes []pages.TreeNode, p pages.Page) []moveOption {
	if p.ParentID == "" {
		return nil
	}
	var out []moveOption
	afterSelf := false
	for _, n := range nodes {
		if n.Page.ParentID != p.ParentID {
			continue
		}
		if n.Page.ID == p.ID {
			afterSelf = true
			continue
		}
		out = append(out, moveOption{ID: n.Page.ID, Title: n.Page.Title, Current: afterSelf})
		afterSelf = false
	}
	return out
}

func (h treeHandlers) change(do func(r *http.Request, u auth.User, id, confirm string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		id := r.PathValue("id")
		err := do(r, u, id, r.PostFormValue("confirm"))
		switch {
		case err != nil:
			h.fail(w, r, err)
		case r.Header.Get("X-Requested-With") == "fetch":
			w.WriteHeader(http.StatusNoContent)
		default:
			http.Redirect(w, r, "/a/"+id, http.StatusSeeOther)
		}
	}
}

func (h treeHandlers) setParent(r *http.Request, u auth.User, id, confirm string) error {
	position := -1
	if v := r.PostFormValue("position"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("%w: position %q", pages.ErrInvalid, v)
		}
		position = n
	}
	return h.d.Pages.SetParent(r.Context(), u, id, r.PostFormValue("parent"), position, confirm)
}

func (h treeHandlers) setInherit(r *http.Request, u auth.User, id, confirm string) error {
	return h.d.Pages.SetInherit(r.Context(), u, id, r.PostFormValue("on") == "1", confirm)
}

func (h pageHandlers) placeUnder(r *http.Request, u auth.User, p pages.Page, parentID string) error {
	if parentID == "" {
		return nil
	}
	parent, err := h.d.Pages.Get(r.Context(), u, parentID)
	if err != nil {
		return err
	}
	if parent.WorkspaceID != p.WorkspaceID {
		if err := h.d.Pages.MoveToWorkspace(r.Context(), u, p.ID, parent.WorkspaceID, ""); err != nil {
			return err
		}
	}
	return h.d.Pages.SetParent(r.Context(), u, p.ID, parentID, -1, "")
}
