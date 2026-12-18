package api

import (
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

type folderJSON struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	ParentID  *int64 `json:"parent_id"`
	CanManage bool   `json:"can_manage"`
}

func toFolderJSON(f pages.Folder) folderJSON {
	out := folderJSON{ID: f.ID, Name: f.Name, CanManage: f.CanManage}
	if f.ParentID != 0 {
		out.ParentID = &f.ParentID
	}
	return out
}

type viewJSON struct {
	ID    int64  `json:"id"`
	Name  string `json:"name"`
	Query string `json:"query"`
}

func pathID(r *http.Request, name string) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		return 0, pages.ErrNotFound
	}
	return n, nil
}

func (a api) setTags(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Tags []string `json:"tags"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	id := r.PathValue("id")
	if _, err := a.d.Pages.SetTags(r.Context(), u, id, in.Tags); err != nil {
		return 0, nil, err
	}
	return a.reply(r, u, id)
}

func (a api) moveToFolder(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		FolderID *int64 `json:"folder_id"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	var folder int64
	if in.FolderID != nil {
		folder = *in.FolderID
	}
	id := r.PathValue("id")
	if err := a.d.Pages.MoveToFolder(r.Context(), u, id, folder); err != nil {
		return 0, nil, err
	}
	return a.reply(r, u, id)
}

func (a api) listTags(r *http.Request, u auth.User) (int, any, error) {
	tags, err := a.d.Pages.TeamTags(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	type tagJSON struct {
		Name  string `json:"name"`
		Count int    `json:"count"`
	}
	out := make([]tagJSON, 0, len(tags))
	for _, t := range tags {
		out = append(out, tagJSON{t.Name, t.Count})
	}
	return http.StatusOK, map[string]any{"tags": out}, nil
}

func (a api) listFolders(r *http.Request, u auth.User) (int, any, error) {
	fs, err := a.d.Pages.Folders(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	out := make([]folderJSON, 0, len(fs))
	for _, f := range fs {
		out = append(out, toFolderJSON(f))
	}
	return http.StatusOK, map[string]any{"folders": out}, nil
}

func (a api) createFolder(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Name     string `json:"name"`
		ParentID int64  `json:"parent_id"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	f, err := a.d.Pages.CreateFolder(r.Context(), u, in.Name, in.ParentID)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, toFolderJSON(f), nil
}

func (a api) renameFolder(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Name string `json:"name"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	fid, err := pathID(r, "fid")
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.RenameFolder(r.Context(), u, fid, in.Name)
}

func (a api) deleteFolder(r *http.Request, u auth.User) (int, any, error) {
	fid, err := pathID(r, "fid")
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.DeleteFolder(r.Context(), u, fid)
}

func (a api) listViews(r *http.Request, u auth.User) (int, any, error) {
	vs, err := a.d.Pages.Views(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	out := make([]viewJSON, 0, len(vs))
	for _, v := range vs {
		out = append(out, viewJSON{v.ID, v.Name, v.Query})
	}
	return http.StatusOK, map[string]any{"views": out}, nil
}

func (a api) saveView(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Name  string `json:"name"`
		Query string `json:"query"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	v, err := a.d.Pages.SaveView(r.Context(), u, in.Name, in.Query)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, viewJSON{v.ID, v.Name, v.Query}, nil
}

func (a api) deleteView(r *http.Request, u auth.User) (int, any, error) {
	vid, err := pathID(r, "vid")
	if err != nil {
		return 0, nil, err
	}
	return http.StatusNoContent, nil, a.d.Pages.DeleteView(r.Context(), u, vid)
}

func (a api) recentPages(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Pages.Recent(r.Context(), u, 20)
	if err != nil {
		return 0, nil, err
	}
	out := make([]pageJSON, 0, len(list))
	for _, p := range list {
		out = append(out, a.pageJSON(p, u.ID))
	}
	return http.StatusOK, map[string]any{"pages": out}, nil
}

func (a api) listOwners(r *http.Request, u auth.User) (int, any, error) {
	ps, err := a.d.Pages.Owners(r.Context(), u)
	if err != nil {
		return 0, nil, err
	}
	out := make([]personJSON, 0, len(ps))
	for _, p := range ps {
		out = append(out, personJSON{p.Email, p.Name})
	}
	return http.StatusOK, map[string]any{"owners": out}, nil
}
