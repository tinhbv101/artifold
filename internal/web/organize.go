package web

import (
	"cmp"
	"encoding/json"
	"html/template"
	"log"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

const (
	quickRecent = 8
	quickMax    = 20
)

var kindOptions = []tab{{"board", "bảng trắng"}, {"sheet", "bảng tính"}, {"design", "thiết kế"}, {"doc", "tài liệu"}, {"tasks", "bảng việc"}, {"form", "biểu mẫu"}, {"db", "cơ sở dữ liệu"}, {"dashboard", "bảng điều khiển"}, {"plain", "trang HTML"}}

type organizeView struct {
	Filter      pages.ListFilter
	FilterQuery string
	Kinds       []tab
	Folders     []pages.Folder
	Owners      []pages.Person
	Tags        []pages.TagCount
	Views       []pages.View
	TagsText    string
	Reviews     []struct{ Key, Label string }
	Workspaces  []pages.Workspace
}

func (o organizeView) FolderName(id int64) string {
	if i := slices.IndexFunc(o.Folders, func(f pages.Folder) bool { return f.ID == id }); i >= 0 {
		return o.Folders[i].Name
	}
	return ""
}

func (o organizeView) ViewURL(query string) template.URL { return template.URL("/?" + query) }

func (o organizeView) ManagedFolder() *pages.Folder {
	i := slices.IndexFunc(o.Folders, func(f pages.Folder) bool { return f.ID == o.Filter.Folder && f.CanManage })
	if i < 0 {
		return nil
	}
	return &o.Folders[i]
}

func (h pageHandlers) listFacets(r *http.Request, u auth.User, f pages.ListFilter) (*organizeView, error) {
	ctx := r.Context()
	o := &organizeView{Filter: f, FilterQuery: f.Values().Encode(), Kinds: kindOptions, Reviews: pages.ReviewStatuses}
	var err error
	if o.Folders, err = h.d.Pages.Folders(ctx, u); err != nil {
		return nil, err
	}
	if o.Owners, err = h.d.Pages.Owners(ctx, u); err != nil {
		return nil, err
	}
	if o.Tags, err = h.d.Pages.TeamTags(ctx, u); err != nil {
		return nil, err
	}
	if o.Views, err = h.d.Pages.Views(ctx, u); err != nil {
		return nil, err
	}
	if o.Workspaces, err = h.d.Pages.Workspaces(ctx, u); err != nil {
		return nil, err
	}
	return o, nil
}

func (h pageHandlers) pageFacets(r *http.Request, u auth.User, p pages.Page) (*organizeView, error) {
	fs, err := h.d.Pages.Folders(r.Context(), u)
	if err != nil {
		return nil, err
	}
	return &organizeView{Folders: fs, TagsText: strings.Join(p.Tags, ", ")}, nil
}

func (h pageHandlers) setTags(r *http.Request, u auth.User, id string) (string, error) {
	_, err := h.d.Pages.SetTags(r.Context(), u, id, strings.Split(r.PostFormValue("tags"), ","))
	return "/a/" + id, err
}

func (h pageHandlers) moveToFolder(r *http.Request, u auth.User, id string) (string, error) {
	var folder int64
	if v := r.PostFormValue("folder"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return "", pages.ErrInvalid
		}
		folder = n
	}
	return "/a/" + id, h.d.Pages.MoveToFolder(r.Context(), u, id, folder)
}

func formID(r *http.Request, name string) (int64, error) {
	n, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil {
		return 0, pages.ErrNotFound
	}
	return n, nil
}

func (h pageHandlers) userAction(do func(r *http.Request, u auth.User) (string, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, _ := auth.UserFrom(r.Context())
		to, err := do(r, u)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
	}
}

func (h pageHandlers) createFolder(r *http.Request, u auth.User) (string, error) {
	var parent int64
	if v := r.PostFormValue("parent"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return "", pages.ErrInvalid
		}
		parent = n
	}
	ws, err := optionalID(r, "workspace")
	if err != nil {
		return "", err
	}
	var f pages.Folder
	if ws != 0 && parent == 0 {
		f, err = h.d.Pages.CreateWorkspaceFolder(r.Context(), u, r.PostFormValue("name"), 0, ws)
	} else {
		f, err = h.d.Pages.CreateFolder(r.Context(), u, r.PostFormValue("name"), parent)
	}
	return "/?folder=" + strconv.FormatInt(f.ID, 10), err
}

func (h pageHandlers) deleteFolder(r *http.Request, u auth.User) (string, error) {
	fid, err := formID(r, "fid")
	if err != nil {
		return "", err
	}
	return "/", h.d.Pages.DeleteFolder(r.Context(), u, fid)
}

func (h pageHandlers) renameFolder(r *http.Request, u auth.User) (string, error) {
	fid, err := formID(r, "fid")
	if err != nil {
		return "", err
	}
	return "/?folder=" + strconv.FormatInt(fid, 10), h.d.Pages.RenameFolder(r.Context(), u, fid, r.PostFormValue("name"))
}

func (h pageHandlers) saveView(r *http.Request, u auth.User) (string, error) {
	v, err := h.d.Pages.SaveView(r.Context(), u, r.PostFormValue("name"), r.PostFormValue("query"))
	return "/?" + v.Query, err
}

func (h pageHandlers) deleteView(r *http.Request, u auth.User) (string, error) {
	vid, err := formID(r, "vid")
	if err != nil {
		return "", err
	}
	return "/", h.d.Pages.DeleteView(r.Context(), u, vid)
}

type quickItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Kind   string `json:"kind,omitempty"`
	Owner  string `json:"owner"`
	URL    string `json:"url"`
	Recent bool   `json:"recent"`
}

func (h pageHandlers) quick(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	recent, err := h.d.Pages.Recent(r.Context(), u, quickRecent)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	out := []quickItem{}
	seen := map[string]bool{}
	add := func(p pages.Page, isRecent bool) {
		if len(out) < quickMax && !seen[p.ID] {
			seen[p.ID] = true
			out = append(out, quickItem{p.ID, p.Title, p.LiveKind, cmp.Or(p.OwnerName, p.OwnerEmail), "/a/" + p.ID, isRecent})
		}
	}
	lower := strings.ToLower(q)
	for _, p := range recent {
		if strings.Contains(strings.ToLower(p.Title), lower) {
			add(p, true)
		}
	}
	matches := []quickItem{}
	if q != "" {
		f := pages.ListFilter{Tab: pages.TabAll, Query: q}
		found, err := h.d.Pages.List(r.Context(), u, f)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		for _, p := range found {
			add(p, false)
		}
		if matches, err = h.quickMatches(r, u, f); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(map[string]any{"pages": out, "matches": matches}); err != nil {
		log.Printf("quick: %v", err)
	}
}
