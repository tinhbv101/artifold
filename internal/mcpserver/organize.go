package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/pages"
)

type TagIn struct {
	ID   string   `json:"id" jsonschema:"page id"`
	Tags []string `json:"tags" jsonschema:"the page's whole new tag list; [] removes all"`
}

type TagOut struct {
	Tags []string `json:"tags" jsonschema:"stored tags: lowercased, without #, sorted"`
}

type FoldersIn struct {
	Action   string `json:"action,omitempty" jsonschema:"list (default), create, rename or delete"`
	ID       int64  `json:"id,omitempty" jsonschema:"folder id, for rename and delete"`
	Name     string `json:"name,omitempty" jsonschema:"folder name, for create and rename"`
	ParentID int64  `json:"parent_id,omitempty" jsonschema:"for create: a top-level folder to nest under; omit for top level"`
}

type FolderOut struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ParentID  int64  `json:"parent_id,omitempty"`
	CanManage bool   `json:"can_manage" jsonschema:"you created it, so you may rename or delete it"`
}

type FoldersOut struct {
	Folders []FolderOut `json:"folders,omitempty"`
	Folder  *FolderOut  `json:"folder,omitempty" jsonschema:"the folder just created"`
}

type MoveIn struct {
	ID       string `json:"id" jsonschema:"page id"`
	FolderID int64  `json:"folder_id,omitempty" jsonschema:"folder to file the page in; 0 or omitted takes it out of its folder"`
}

const (
	tagDesc     = "Replace a page's tags (edit access needed). Tags are free text shared by the team, at most 20 per page, 40 characters each, no commas. list shows each page's tags and filters by tag."
	foldersDesc = "List the team's folders, or create, rename or delete one. Folders nest one level; any member may create one, only its creator may rename or delete it; deleting it unfiles its pages and removes its subfolders."
	moveDesc    = "File a page you own in a folder, or take it out with folder_id 0."
)

func (h *handler) addOrganizeTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "tag", Description: tagDesc}, h.tag)
	mcp.AddTool(srv, &mcp.Tool{Name: "folders", Description: foldersDesc}, h.folders)
	mcp.AddTool(srv, &mcp.Tool{Name: "move", Description: moveDesc}, h.move)
}

func listFilter(in ListIn, tab pages.Tab) (pages.ListFilter, error) {
	q := url.Values{"tab": {string(tab)}, "q": {in.Query}, "kind": {in.Kind}, "owner": {in.Owner}, "tag": {in.Tag},
		"updated_from": {in.UpdatedFrom}, "updated_to": {in.UpdatedTo}, "review": {in.Review}}
	if in.Folder != 0 {
		q.Set("folder", strconv.FormatInt(in.Folder, 10))
	}
	if in.Workspace != 0 {
		q.Set("workspace", strconv.FormatInt(in.Workspace, 10))
	}
	return pages.ParseFilter(q)
}

func (h *handler) tag(ctx context.Context, req *mcp.CallToolRequest, in TagIn) (*mcp.CallToolResult, TagOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, TagOut{}, toolErr("tag", err)
	}
	tags, err := h.svc.SetTags(ctx, u, in.ID, in.Tags)
	if err != nil {
		return nil, TagOut{}, toolErr("tag", err)
	}
	return nil, TagOut{Tags: tags}, nil
}

func folderOut(f pages.Folder) FolderOut {
	return FolderOut{ID: f.ID, Name: f.Name, ParentID: f.ParentID, CanManage: f.CanManage}
}

func (h *handler) folders(ctx context.Context, req *mcp.CallToolRequest, in FoldersIn) (*mcp.CallToolResult, FoldersOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, FoldersOut{}, toolErr("folders", err)
	}
	var out FoldersOut
	switch in.Action {
	case "", "list":
		var fs []pages.Folder
		if fs, err = h.svc.Folders(ctx, u); err == nil {
			out.Folders = make([]FolderOut, 0, len(fs))
			for _, f := range fs {
				out.Folders = append(out.Folders, folderOut(f))
			}
		}
	case "create":
		var f pages.Folder
		if f, err = h.svc.CreateFolder(ctx, u, in.Name, in.ParentID); err == nil {
			fo := folderOut(f)
			out.Folder = &fo
		}
	case "rename":
		err = h.svc.RenameFolder(ctx, u, in.ID, in.Name)
	case "delete":
		err = h.svc.DeleteFolder(ctx, u, in.ID)
	default:
		err = fmt.Errorf("%w: action must be list, create, rename or delete", pages.ErrInvalid)
	}
	if errors.Is(err, pages.ErrForbidden) {
		return nil, FoldersOut{}, errors.New("forbidden: only the folder's creator can rename or delete it")
	}
	if err != nil {
		return nil, FoldersOut{}, toolErr("folders", err)
	}
	return nil, out, nil
}

func (h *handler) move(ctx context.Context, req *mcp.CallToolRequest, in MoveIn) (*mcp.CallToolResult, OKOut, error) {
	u, err := h.user(ctx, req)
	if err == nil {
		err = h.svc.MoveToFolder(ctx, u, in.ID, in.FolderID)
	}
	if err != nil {
		return nil, OKOut{}, ownerOnly("move", "move it", err)
	}
	return nil, OKOut{OK: true}, nil
}
