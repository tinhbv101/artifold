package api

import (
	"cmp"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/export"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/design"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type personJSON struct {
	Email string `json:"email"`
	Name  string `json:"name"`
}

type pageJSON struct {
	ID         string     `json:"id"`
	Title      string     `json:"title"`
	Version    int        `json:"version"`
	Owner      personJSON `json:"owner"`
	Role       string     `json:"role"`
	Visibility string     `json:"visibility"`
	Pinned     bool       `json:"pinned"`
	DeletedAt  *string    `json:"deleted_at"`
	UpdatedAt  string     `json:"updated_at"`
	ThumbURL   *string    `json:"thumb_url"`
	ThumbRev   *int64     `json:"thumb_rev,omitempty"` // file mtime in Unix seconds, for client cache keys
	ExportURL  *string    `json:"export_url"`
	Exports    []string   `json:"exports"` // formats of /export.{pdf|png}; never null
	// Live kind ("board", "sheet", "design"); omitted for a plain page.
	Kind string `json:"kind,omitempty"`
	// Search results only: plain snippet text and the first match's [start, end) byte offsets in it.
	Snippet      string   `json:"snippet,omitempty"`
	SnippetMatch []int    `json:"snippet_match,omitempty"`
	Tags         []string `json:"tags"`
	FolderID     *int64   `json:"folder_id"`
	WorkspaceID  *int64   `json:"workspace_id"`
	Review       string   `json:"review"`
	Outdated     bool     `json:"outdated,omitempty"`
	LockedAt     *string  `json:"locked_at,omitempty"`
	LockedBy     string   `json:"locked_by,omitempty"`
	CanLock      bool     `json:"can_lock,omitempty"`
	CanUnlock    bool     `json:"can_unlock,omitempty"`
	EditorsLock  bool     `json:"editors_lock,omitempty"`
}

type pageDetailJSON struct {
	pageJSON
	FrameURL       string `json:"frame_url"`
	RefreshAfterMs int64  `json:"refresh_after_ms"`
	Shell          bool   `json:"shell"`
}

// Wire role names differ from the internal view/edit.
var wireRoles = map[pages.Role]string{pages.RoleNone: "none", pages.RoleView: "viewer", pages.RoleEdit: "editor", pages.RoleOwner: "owner"}

// parseRole accepts "viewer" and "editor", plus "none" when allowNone.
func parseRole(s string, allowNone bool) (pages.Role, error) {
	switch {
	case s == "viewer":
		return pages.RoleView, nil
	case s == "editor":
		return pages.RoleEdit, nil
	case s == "none" && allowNone:
		return pages.RoleNone, nil
	}
	return pages.RoleNone, fmt.Errorf("%w: role %q", pages.ErrInvalid, s)
}

func visibility(p pages.Page) string {
	switch {
	case p.TeamAccess != pages.RoleNone:
		return "team"
	case p.Shared:
		return "shared"
	}
	return "private"
}

func (a api) pageJSON(r *http.Request, p pages.Page) pageJSON {
	out := pageJSON{ID: p.ID, Title: p.Title, Version: p.CurrentVersion, Owner: personJSON{p.OwnerEmail, p.OwnerName},
		Role: wireRoles[p.MyRole], Visibility: visibility(p), Pinned: p.Pinned, DeletedAt: optTS(p.DeletedAt), UpdatedAt: ts(p.UpdatedAt), Kind: p.LiveKind,
		Snippet: p.Snippet, SnippetMatch: p.SnippetMatch, Exports: []string{}, Tags: append([]string{}, p.Tags...), Review: cmp.Or(p.Review, pages.ReviewDraft), Outdated: p.Outdated,
		LockedAt: optTS(p.LockedAt), LockedBy: p.LockedBy, CanLock: p.CanLock, CanUnlock: p.CanUnlock, EditorsLock: p.EditorsLock}
	if p.FolderID != 0 {
		out.FolderID = &p.FolderID
	}
	out.WorkspaceID = optID(p.WorkspaceID)
	// Null until the JPEG exists so clients never cache an error response as the thumbnail.
	if p.DeletedAt == nil && a.d.Thumbs != nil {
		if rev := a.d.Thumbs.Rev(p.ID, p.CurrentVersion, p.LiveKind != ""); rev != 0 {
			thumb := a.contentURL(r, p.ID, p.CurrentVersion, "_thumb.jpg")
			out.ThumbURL, out.ThumbRev = &thumb, &rev
		}
	}
	if p.LiveKind == sheet.Kind.Name && p.DeletedAt == nil {
		export := a.d.Cfg.AppOrigin + "/api/v1/pages/" + p.ID + "/export.xlsx"
		out.ExportURL = &export
	}
	if p.DeletedAt == nil && a.d.Export.Enabled() {
		// Apps have no artboard picker, and a design PNG needs one.
		out.Exports = slices.DeleteFunc(append([]string{}, export.Formats(p.LiveKind)...), func(f string) bool { return p.LiveKind == design.Kind.Name && f == "png" })
	}
	return out
}

// exportFile streams the current version rendered by Chrome as format.
func (a api) exportFile(format string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// GET routes also match HEAD, which must not spend a render.
		if r.Method == http.MethodHead {
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		u, _ := auth.UserFrom(r.Context())
		res, err := a.d.Export.Export(r.Context(), u.ID, r.PathValue("id"), format, r.URL.Query().Get("artboard"))
		if err != nil {
			status, msg := export.Message(err)
			switch status {
			case http.StatusInternalServerError:
				log.Printf("api export %s %s: %v", r.PathValue("id"), format, err)
			case http.StatusTooManyRequests, http.StatusServiceUnavailable:
				w.Header().Set("Retry-After", "10")
			}
			writeError(w, status, msg)
			return
		}
		w.Header().Set("Content-Type", res.MIME)
		w.Header().Set("Content-Disposition", sheet.ContentDisposition(res.Filename, format))
		w.Header().Set("Content-Length", strconv.Itoa(len(res.Data)))
		_, _ = w.Write(res.Data) // the client went away; nothing to report
	})
}

// export streams a sheet page as .xlsx; a page that is not a sheet is not found.
func (a api) export(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	err := sheet.ServeExport(w, r, a.d.Live, u.ID, r.PathValue("id"))
	switch {
	case errors.Is(err, sheet.ErrBusy):
		w.Header().Set("Retry-After", "10")
		writeError(w, http.StatusServiceUnavailable, err.Error())
	case errors.Is(err, sheet.ErrHeavy):
		writeError(w, http.StatusUnprocessableEntity, err.Error())
	case errors.Is(err, live.ErrNotLive):
		a.fail(w, r, pages.ErrNotFound)
	case err != nil:
		a.fail(w, r, err)
	}
}

// reply fetches the page again so writes answer with its current state.
func (a api) reply(r *http.Request, u auth.User, id string) (int, any, error) {
	p, err := a.d.Pages.Get(r.Context(), u, id)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, a.pageJSON(r, p), nil
}

const maxListLimit = 500

func (a api) listPages(r *http.Request, u auth.User) (int, any, error) {
	f, err := pages.ParseFilter(r.URL.Query())
	if err != nil {
		return 0, nil, err
	}
	q := r.URL.Query()
	part := pages.Part{After: q.Get("cursor")}
	if v := q.Get("limit"); v != "" {
		if part.Limit, err = strconv.Atoi(v); err != nil || part.Limit < 1 || part.Limit > maxListLimit {
			return 0, nil, fmt.Errorf("%w: limit must be 1 to %d", pages.ErrInvalid, maxListLimit)
		}
	}
	list, next, err := a.d.Pages.ListPart(r.Context(), u, f, part)
	if err != nil {
		return 0, nil, err
	}
	out := make([]pageJSON, 0, len(list))
	for _, p := range list {
		out = append(out, a.pageJSON(r, p))
	}
	body := map[string]any{"pages": out, "unread": a.badge(r.Context(), u.ID)}
	if next != "" {
		body["next_cursor"] = next
	}
	if part.After == "" {
		ms, err := a.d.Pages.Matches(r.Context(), u, f, maxMatches)
		if err != nil {
			return 0, nil, err
		}
		if len(ms) > 0 {
			body["matches"] = a.matchesJSON(ms)
		}
	}
	return http.StatusOK, body, nil
}

func (a api) createPage(r *http.Request, u auth.User) (int, any, error) {
	fields, files, err := pages.ReadUpload(r)
	if err != nil {
		return 0, nil, err
	}
	title, files, err := templates.Apply(fields["template"], fields["title"], files)
	if err != nil {
		return 0, nil, err
	}
	p, err := a.d.Pages.Create(r.Context(), u, title, files)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, a.pageJSON(r, p), nil
}

func (a api) getPage(r *http.Request, u auth.User) (int, any, error) {
	p, err := a.d.Pages.Get(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	if err := a.d.Pages.Visit(r.Context(), u, p.ID); err != nil {
		log.Printf("api visit: %v", err)
	}
	return http.StatusOK, pageDetailJSON{a.pageJSON(r, p), a.frameURL(r, p.ID, p.CurrentVersion), a.refreshMs(), a.d.Pages.ShellVersion(p.ID, p.CurrentVersion)}, nil
}

func (a api) frameURLHandler(r *http.Request, u auth.User) (int, any, error) {
	p, err := a.d.Pages.Get(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]any{"url": a.frameURL(r, p.ID, p.CurrentVersion), "refresh_after_ms": a.refreshMs(),
		"version": p.CurrentVersion, "shell": a.d.Pages.ShellVersion(p.ID, p.CurrentVersion)}, nil
}

func (a api) renamePage(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Title string `json:"title"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	id := r.PathValue("id")
	if err := a.d.Pages.Rename(r.Context(), u, id, in.Title); err != nil {
		return 0, nil, err
	}
	return a.reply(r, u, id)
}

func (a api) trashPage(r *http.Request, u auth.User) (int, any, error) {
	return http.StatusNoContent, nil, a.d.Pages.Delete(r.Context(), u, r.PathValue("id"))
}

func (a api) restorePage(r *http.Request, u auth.User) (int, any, error) {
	id := r.PathValue("id")
	var in struct {
		Confirm string `json:"confirm"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			return 0, nil, err
		}
	}
	if err := dashboard.Restore(r.Context(), a.d.Live, a.d.Pages, u, id, in.Confirm); err != nil {
		return 0, nil, err
	}
	return a.reply(r, u, id)
}

func (a api) newVersion(r *http.Request, u auth.User) (int, any, error) {
	fields, files, err := pages.ReadUpload(r)
	if err != nil {
		return 0, nil, err
	}
	base, err := strconv.Atoi(fields["base_version"])
	if err != nil || base < 1 {
		return 0, nil, fmt.Errorf("%w: base_version is required", pages.ErrInvalid)
	}
	var title *string
	if t := fields["title"]; t != "" {
		title = &t
	}
	p, err := a.d.Pages.NewVersion(r.Context(), u, r.PathValue("id"), base, files, title)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, a.pageJSON(r, p), nil
}

func (a api) listVersions(r *http.Request, u auth.User) (int, any, error) {
	id := r.PathValue("id")
	versions, err := a.d.Pages.ListVersions(r.Context(), u, id)
	if err != nil {
		return 0, nil, err
	}
	type versionJSON struct {
		Version   int    `json:"version"`
		CreatedAt string `json:"created_at"`
		CreatedBy string `json:"created_by"`
		FrameURL  string `json:"frame_url"`
	}
	out := make([]versionJSON, 0, len(versions))
	for _, v := range versions {
		out = append(out, versionJSON{v.Number, ts(v.CreatedAt), v.AuthorEmail, a.frameURL(r, id, v.Number)})
	}
	return http.StatusOK, map[string]any{"versions": out}, nil
}

func (a api) restoreVersion(r *http.Request, u auth.User) (int, any, error) {
	n, err := strconv.Atoi(r.PathValue("v"))
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	p, err := a.d.Pages.RestoreVersion(r.Context(), u, r.PathValue("id"), n)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, a.pageJSON(r, p), nil
}

func (a api) pin(on bool) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		return http.StatusNoContent, nil, a.d.Pages.Pin(r.Context(), u, r.PathValue("id"), on)
	}
}

type commentJSON struct {
	ID        int64      `json:"id"`
	Body      string     `json:"body"`
	CreatedAt string     `json:"created_at"`
	Author    personJSON `json:"author"`
	CanDelete bool       `json:"can_delete"`
	Guest     bool       `json:"guest,omitempty"`
}

func toCommentJSON(c pages.Comment) commentJSON {
	return commentJSON{c.ID, c.Body, ts(c.CreatedAt), personJSON{c.AuthorEmail, c.AuthorName}, c.CanDelete, c.Guest}
}

func (a api) listComments(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Pages.ListComments(r.Context(), u, r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	out := make([]commentJSON, 0, len(list))
	for _, c := range list {
		out = append(out, toCommentJSON(c))
	}
	return http.StatusOK, map[string]any{"comments": out}, nil
}

func (a api) addComment(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Body string `json:"body"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	c, err := a.d.Pages.AddComment(r.Context(), u, r.PathValue("id"), in.Body)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, toCommentJSON(c), nil
}

func (a api) deleteComment(r *http.Request, u auth.User) (int, any, error) {
	cid, err := strconv.ParseInt(r.PathValue("cid"), 10, 64)
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	var guest *bool
	if s := r.URL.Query().Get("guest"); s != "" {
		on, err := strconv.ParseBool(s)
		if err != nil {
			return 0, nil, fmt.Errorf("%w: guest must be true or false", pages.ErrInvalid)
		}
		guest = &on
	}
	return http.StatusNoContent, nil, a.d.Pages.DeleteAnyComment(r.Context(), u, r.PathValue("id"), cid, guest)
}
