package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/live/dashboard"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

type IDIn struct {
	ID string `json:"id" jsonschema:"page id"`
}

type OKOut struct {
	OK bool `json:"ok"`
}

type RenameIn struct {
	ID    string `json:"id" jsonschema:"page id"`
	Title string `json:"title" jsonschema:"new title"`
}

type VersionOut struct {
	Version   int    `json:"version"`
	Author    string `json:"author" jsonschema:"author email"`
	CreatedAt string `json:"created_at" jsonschema:"RFC 3339 time"`
	SizeBytes int64  `json:"size_bytes"`
}

type VersionsOut struct {
	Versions []VersionOut `json:"versions" jsonschema:"newest first"`
}

type RestoreVersionIn struct {
	ID      string `json:"id" jsonschema:"page id"`
	Version int    `json:"version" jsonschema:"older version to bring back"`
}

type RestoreVersionOut struct {
	ID      string `json:"id"`
	Version int    `json:"version" jsonschema:"the new current version, a copy of the restored one"`
}

type PinIn struct {
	ID     string `json:"id" jsonschema:"page id"`
	Pinned bool   `json:"pinned"`
}

type CommentIn struct {
	ID   string `json:"id" jsonschema:"page id"`
	Body string `json:"body" jsonschema:"comment text; @name or @email mentions notify people who can view the page"`
}

type CommentOut struct {
	ID         int64  `json:"id"`
	Author     string `json:"author" jsonschema:"author email"`
	AuthorName string `json:"author_name"`
	Body       string `json:"body"`
	CreatedAt  string `json:"created_at" jsonschema:"RFC 3339 time"`
	CanDelete  bool   `json:"can_delete"`
	Guest      bool   `json:"guest,omitempty" jsonschema:"left by a visitor of the public link; its id is counted apart from members' comments"`
}

type CommentsOut struct {
	Comments []CommentOut `json:"comments" jsonschema:"oldest first"`
}

type DeleteCommentIn struct {
	ID        string `json:"id" jsonschema:"page id"`
	CommentID int64  `json:"comment_id"`
	Guest     *bool  `json:"guest,omitempty" jsonschema:"the guest value comments gave for it; needed when a guest's comment has the same id"`
}

type ShareOut struct {
	Email string `json:"email"`
	Role  string `json:"role" jsonschema:"view or edit"`
}

type SharingOut struct {
	Shares      []ShareOut      `json:"shares"`
	GroupShares []GroupShareOut `json:"group_shares"`
	TeamRole    string          `json:"team_role" jsonschema:"view, edit or none"`
	Workspace   int64           `json:"workspace,omitempty" jsonschema:"workspace id; team access then reaches only its members"`
	PublicURL   string          `json:"public_url,omitempty" jsonschema:"set when the public link is on"`
}

type ShareIn struct {
	ID    string `json:"id" jsonschema:"page id"`
	Email string `json:"email,omitempty" jsonschema:"a whitelisted member's email; leave empty when sharing with a group"`
	Group int64  `json:"group,omitempty" jsonschema:"a group id from groups, instead of email"`
	Role  string `json:"role" jsonschema:"view, edit, or none to remove the share"`
}

type RoleIn struct {
	ID   string `json:"id" jsonschema:"page id"`
	Role string `json:"role" jsonschema:"view, edit, or none to turn team access off"`
}

type PublicLinkIn struct {
	ID            string  `json:"id" jsonschema:"page id"`
	Enabled       bool    `json:"enabled" jsonschema:"true makes the page readable by anyone with the link"`
	Expires       *string `json:"expires,omitempty" jsonschema:"last day the link works, YYYY-MM-DD (UTC+7); empty string removes the expiry; omit to keep"`
	OpensAt       *string `json:"opens_at,omitempty" jsonschema:"when the link opens, RFC 3339 with an offset, before the expiry; until then visitors see only that time; empty string opens it now; omit to keep"`
	Password      string  `json:"password,omitempty" jsonschema:"set a password visitors must enter (8-128 characters); omit to keep"`
	ClearPassword bool    `json:"clear_password,omitempty" jsonschema:"remove the link's password"`
	GuestComments *bool   `json:"guest_comments,omitempty" jsonschema:"let visitors comment under a display name; omit to keep"`
	Confirm       string  `json:"confirm,omitempty" jsonschema:"only after a needs confirm answer and the user's yes: the value it gave"`
}

type PublicLinkOut struct {
	PublicURL     string `json:"public_url,omitempty"`
	Expires       string `json:"expires,omitempty"`
	OpensAt       string `json:"opens_at,omitempty" jsonschema:"set while the link is not open yet, RFC 3339"`
	HasPassword   bool   `json:"has_password,omitempty"`
	GuestComments bool   `json:"guest_comments,omitempty"`
}

type NotificationsIn struct {
	Before int64 `json:"before,omitempty" jsonschema:"return items older than this id"`
	Limit  int   `json:"limit,omitempty" jsonschema:"1-100, default 50"`
}

type NotificationOut struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind" jsonschema:"mention, reply, comment, share, reminder or another"`
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	ActorName string `json:"actor_name"`
	Ref       string `json:"ref,omitempty"`
	CreatedAt string `json:"created_at" jsonschema:"RFC 3339 time"`
	Read      bool   `json:"read"`
	Note      string `json:"note,omitempty" jsonschema:"what the user wrote on their own reminder; one without page_id is about a page they can no longer open"`
}

type NotificationsOut struct {
	Items  []NotificationOut `json:"items" jsonschema:"newest first"`
	Unread int               `json:"unread"`
}

type MarkReadIn struct {
	IDs    []int64 `json:"ids,omitempty"`
	All    bool    `json:"all,omitempty"`
	PageID string  `json:"page_id,omitempty" jsonschema:"mark all your unread notifications for this page read"`
}

type MarkReadOut struct {
	Unread int `json:"unread"`
}

type RestoreIn struct {
	ID      string `json:"id" jsonschema:"page id"`
	Confirm string `json:"confirm,omitempty" jsonschema:"the confirm code from the error, only after the user agreed to what it names"`
}

func (h *handler) addManageTools(srv *mcp.Server) {
	mcp.AddTool(srv, &mcp.Tool{Name: "restore", Description: "Bring a page you own back from the trash. Its public link stays off. When access inherited in the page tree would come back too, or when visitors would see the page on a published site or its data on a public dashboard again, it fails with a confirm code; call again with that code once the user agrees."}, h.restore)
	mcp.AddTool(srv, &mcp.Tool{Name: "rename", Description: "Change a page's title (edit access needed); no new version is made."}, h.rename)
	mcp.AddTool(srv, &mcp.Tool{Name: "versions", Description: "List a page's versions, newest first."}, h.versions)
	mcp.AddTool(srv, &mcp.Tool{Name: "restore_version", Description: "Publish a copy of an older version as the new current version (edit access needed)."}, h.restoreVersion)
	mcp.AddTool(srv, &mcp.Tool{Name: "pin", Description: "Pin or unpin a page at the top of your own lists."}, h.pin)
	mcp.AddTool(srv, &mcp.Tool{Name: "comments", Description: "Read a page's comments, oldest first."}, h.comments)
	mcp.AddTool(srv, &mcp.Tool{Name: "comment", Description: "Add a comment to a page you can view, under your name."}, h.comment)
	mcp.AddTool(srv, &mcp.Tool{Name: "delete_comment", Description: "Delete your own comment, any comment on a page you own, or a guest's comment (guest:true) on a page you can edit."}, h.deleteComment)
	mcp.AddTool(srv, &mcp.Tool{Name: "sharing", Description: "Show who a page you own is shared with, its team access and its public link."}, h.sharing)
	mcp.AddTool(srv, &mcp.Tool{Name: "share", Description: "Share a page you own with a whitelisted member (email) or a group (group id from groups) as view or edit, or remove the share with role none."}, h.share)
	mcp.AddTool(srv, &mcp.Tool{Name: "team_access", Description: "Give every whitelisted member view or edit access to a page you own, or turn it off with none. For a page in a workspace this reaches only that workspace's members."}, h.teamAccess)
	mcp.AddTool(srv, &mcp.Tool{Name: "public_link", Description: "Turn a page's public link on or off (owner only). Anyone with the link can read the page without signing in; ask the user before turning it on. While turning it on you may also set an opening time, an expiry day, a password and guest comments; options you omit are kept, also across off and on. Changing the password, expiry or opening time signs out visitors already viewing. For a dashboard with public data on, the first call answers needs confirm and names the source pages whose data becomes public; so does making an expired link work again or opening a scheduled one sooner."}, h.publicLink)
	mcp.AddTool(srv, &mcp.Tool{Name: "notifications", Description: "Your notifications (mentions, replies, comments, shares), newest first, with the unread count."}, h.notifications)
	mcp.AddTool(srv, &mcp.Tool{Name: "mark_read", Description: "Mark notifications read by id, all of one page with page_id, or all with all:true."}, h.markRead)
}

func ownerOnly(tool, what string, err error) error {
	if ask, ok := audienceErr(err); ok {
		return ask
	}
	if errors.Is(err, pages.ErrForbidden) {
		return errors.New("forbidden: only the page owner can " + what)
	}
	return toolErr(tool, err)
}

func rfc3339(t time.Time) string { return t.UTC().Format(time.RFC3339) }

func (h *handler) restore(ctx context.Context, req *mcp.CallToolRequest, in RestoreIn) (*mcp.CallToolResult, OKOut, error) {
	u, err := h.user(ctx, req)
	if err == nil {
		err = dashboard.Restore(ctx, h.boards, h.svc, u, in.ID, in.Confirm)
	}
	if err != nil {
		return nil, OKOut{}, ownerOnly("restore", "restore it", err)
	}
	return nil, OKOut{OK: true}, nil
}

func (h *handler) rename(ctx context.Context, req *mcp.CallToolRequest, in RenameIn) (*mcp.CallToolResult, OKOut, error) {
	u, err := h.user(ctx, req)
	if err == nil {
		err = h.svc.Rename(ctx, u, in.ID, in.Title)
	}
	if err != nil {
		return nil, OKOut{}, toolErr("rename", err)
	}
	return nil, OKOut{OK: true}, nil
}

func (h *handler) versions(ctx context.Context, req *mcp.CallToolRequest, in IDIn) (*mcp.CallToolResult, VersionsOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, VersionsOut{}, toolErr("versions", err)
	}
	vs, err := h.svc.ListVersions(ctx, u, in.ID)
	if err != nil {
		return nil, VersionsOut{}, toolErr("versions", err)
	}
	out := VersionsOut{Versions: make([]VersionOut, 0, len(vs))}
	for _, v := range vs {
		out.Versions = append(out.Versions, VersionOut{v.Number, v.AuthorEmail, rfc3339(v.CreatedAt), v.SizeBytes})
	}
	return nil, out, nil
}

func (h *handler) restoreVersion(ctx context.Context, req *mcp.CallToolRequest, in RestoreVersionIn) (*mcp.CallToolResult, RestoreVersionOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, RestoreVersionOut{}, toolErr("restore_version", err)
	}
	p, err := h.svc.RestoreVersion(ctx, u, in.ID, in.Version)
	if err != nil {
		return nil, RestoreVersionOut{}, toolErr("restore_version", err)
	}
	return nil, RestoreVersionOut{ID: p.ID, Version: p.CurrentVersion}, nil
}

func (h *handler) pin(ctx context.Context, req *mcp.CallToolRequest, in PinIn) (*mcp.CallToolResult, OKOut, error) {
	u, err := h.user(ctx, req)
	if err == nil {
		err = h.svc.Pin(ctx, u, in.ID, in.Pinned)
	}
	if err != nil {
		return nil, OKOut{}, toolErr("pin", err)
	}
	return nil, OKOut{OK: true}, nil
}

func commentOut(c pages.Comment) CommentOut {
	return CommentOut{c.ID, c.AuthorEmail, c.AuthorName, c.Body, rfc3339(c.CreatedAt), c.CanDelete, c.Guest}
}

func (h *handler) comments(ctx context.Context, req *mcp.CallToolRequest, in IDIn) (*mcp.CallToolResult, CommentsOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, CommentsOut{}, toolErr("comments", err)
	}
	cs, err := h.svc.ListComments(ctx, u, in.ID)
	if err != nil {
		return nil, CommentsOut{}, toolErr("comments", err)
	}
	out := CommentsOut{Comments: make([]CommentOut, 0, len(cs))}
	for _, c := range cs {
		out.Comments = append(out.Comments, commentOut(c))
	}
	return nil, out, nil
}

func (h *handler) comment(ctx context.Context, req *mcp.CallToolRequest, in CommentIn) (*mcp.CallToolResult, CommentOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, CommentOut{}, toolErr("comment", err)
	}
	c, err := h.svc.AddComment(ctx, u, in.ID, in.Body)
	if err != nil {
		return nil, CommentOut{}, toolErr("comment", err)
	}
	return nil, commentOut(c), nil
}

func (h *handler) deleteComment(ctx context.Context, req *mcp.CallToolRequest, in DeleteCommentIn) (*mcp.CallToolResult, OKOut, error) {
	u, err := h.user(ctx, req)
	if err == nil {
		err = h.svc.DeleteAnyComment(ctx, u, in.ID, in.CommentID, in.Guest)
	}
	if err != nil {
		return nil, OKOut{}, toolErr("delete_comment", err)
	}
	return nil, OKOut{OK: true}, nil
}

func (h *handler) sharing(ctx context.Context, req *mcp.CallToolRequest, in IDIn) (*mcp.CallToolResult, SharingOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, SharingOut{}, toolErr("sharing", err)
	}
	shares, err := h.svc.ListShares(ctx, u, in.ID)
	if err != nil {
		return nil, SharingOut{}, ownerOnly("sharing", "see its sharing", err)
	}
	p, err := h.svc.Get(ctx, u, in.ID)
	if err != nil {
		return nil, SharingOut{}, toolErr("sharing", err)
	}
	tok, err := h.svc.PublicLink(ctx, u, in.ID)
	if err != nil {
		return nil, SharingOut{}, toolErr("sharing", err)
	}
	gs, err := h.svc.ListGroupShares(ctx, u, in.ID)
	if err != nil {
		return nil, SharingOut{}, toolErr("sharing", err)
	}
	out := SharingOut{Shares: make([]ShareOut, 0, len(shares)), GroupShares: groupSharesOut(gs), TeamRole: p.TeamAccess.String(),
		Workspace: p.WorkspaceID, PublicURL: h.publicURL(tok)}
	for _, s := range shares {
		out.Shares = append(out.Shares, ShareOut{s.Email, s.Role.String()})
	}
	return nil, out, nil
}

func (h *handler) publicURL(tok string) string {
	if tok == "" {
		return ""
	}
	return h.appOrigin + "/p/" + tok
}

func roleOrNone(s string) (pages.Role, error) {
	if s == "none" {
		return pages.RoleNone, nil
	}
	return pages.ParseRole(s)
}

func (h *handler) share(ctx context.Context, req *mcp.CallToolRequest, in ShareIn) (*mcp.CallToolResult, OKOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, OKOut{}, toolErr("share", err)
	}
	r, err := roleOrNone(in.Role)
	if err != nil {
		return nil, OKOut{}, toolErr("share", err)
	}
	switch {
	case (in.Group != 0) == (in.Email != ""):
		return nil, OKOut{}, toolErr("share", fmt.Errorf("%w: give either email or group", pages.ErrInvalid))
	case in.Group != 0:
		err = h.svc.SetGroupShare(ctx, u, in.ID, in.Group, r)
	case r == pages.RoleNone:
		err = h.svc.RemoveShare(ctx, u, in.ID, in.Email)
	default:
		err = h.svc.SetShare(ctx, u, in.ID, in.Email, r)
	}
	if err != nil {
		return nil, OKOut{}, ownerOnly("share", "share it", err)
	}
	return nil, OKOut{OK: true}, nil
}

func (h *handler) teamAccess(ctx context.Context, req *mcp.CallToolRequest, in RoleIn) (*mcp.CallToolResult, OKOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, OKOut{}, toolErr("team_access", err)
	}
	r, err := roleOrNone(in.Role)
	if err != nil {
		return nil, OKOut{}, toolErr("team_access", err)
	}
	if err := h.svc.SetTeamAccess(ctx, u, in.ID, r); err != nil {
		return nil, OKOut{}, ownerOnly("team_access", "change team access", err)
	}
	return nil, OKOut{OK: true}, nil
}

func (h *handler) publicLink(ctx context.Context, req *mcp.CallToolRequest, in PublicLinkIn) (*mcp.CallToolResult, PublicLinkOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, PublicLinkOut{}, toolErr("public_link", err)
	}
	if !in.Enabled {
		if err := h.svc.DisablePublicLink(ctx, u, in.ID); err != nil {
			return nil, PublicLinkOut{}, ownerOnly("public_link", "change its public link", err)
		}
		return nil, PublicLinkOut{}, nil
	}
	o, err := dashboard.EnableLink(ctx, h.boards, h.svc, u, in.ID, pages.LinkPatch{Expires: in.Expires, OpensAt: in.OpensAt, Password: in.Password, ClearPassword: in.ClearPassword, GuestComments: in.GuestComments}, in.Confirm)
	if err != nil {
		return nil, PublicLinkOut{}, ownerOnly("public_link", "change its public link", err)
	}
	out := PublicLinkOut{PublicURL: h.publicURL(o.Token), HasPassword: o.HasPassword, GuestComments: o.GuestComments}
	if !o.ExpiresAt.IsZero() {
		out.Expires = o.ExpiresAt.In(pages.LinkZone).AddDate(0, 0, -1).Format("2006-01-02")
	}
	if !o.OpensAt.IsZero() {
		out.OpensAt = rfc3339(o.OpensAt)
	}
	return nil, out, nil
}

func (h *handler) notifications(ctx context.Context, req *mcp.CallToolRequest, in NotificationsIn) (*mcp.CallToolResult, NotificationsOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, NotificationsOut{}, toolErr("notifications", err)
	}
	limit := 50
	if in.Limit != 0 {
		limit = min(max(in.Limit, 1), 100)
	}
	items, unread, err := h.notes.Feed(ctx, h.svc, h.users, u.ID, max(in.Before, 0), limit)
	if err != nil {
		return nil, NotificationsOut{}, toolErr("notifications", err)
	}
	out := NotificationsOut{Items: make([]NotificationOut, 0, len(items)), Unread: unread}
	for _, it := range items {
		out.Items = append(out.Items, NotificationOut{it.ID, it.Kind, it.PageID, it.PageTitle, it.ActorName, cmp.Or(notify.EventText(u.Lang, it.Note, it.ActorName), notify.TimeOffText(u.Lang, it.Note, it.ActorName), notify.GoalText(u.Lang, it.Note), it.Ref), rfc3339(it.CreatedAt), it.Read, it.Memo})
	}
	return nil, out, nil
}

func (h *handler) markRead(ctx context.Context, req *mcp.CallToolRequest, in MarkReadIn) (*mcp.CallToolResult, MarkReadOut, error) {
	u, err := h.user(ctx, req)
	if err != nil {
		return nil, MarkReadOut{}, toolErr("mark_read", err)
	}
	ids := in.IDs
	if in.All {
		ids = nil
	} else if ids == nil {
		ids = []int64{}
	}
	if !in.All && in.PageID != "" {
		err = h.notes.MarkPageRead(ctx, u.ID, in.PageID)
	} else {
		err = h.notes.MarkRead(ctx, u.ID, ids)
	}
	if err != nil {
		return nil, MarkReadOut{}, toolErr("mark_read", err)
	}
	_, unread, err := h.notes.Feed(ctx, h.svc, h.users, u.ID, 0, 0)
	if err != nil {
		return nil, MarkReadOut{}, toolErr("mark_read", err)
	}
	return nil, MarkReadOut{Unread: unread}, nil
}
