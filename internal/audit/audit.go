// Package audit stores who did what to pages, the team library and the whitelist.
package audit

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"strings"
	"time"
)

const (
	ActionCreate          = "create"
	ActionPublish         = "publish"
	ActionRename          = "rename"
	ActionDelete          = "delete"
	ActionRestore         = "restore"
	ActionShare           = "share"
	ActionUnshare         = "unshare"
	ActionTeamAccess      = "team_access"
	ActionPublicLinkOn    = "public_link_on"
	ActionPublicLinkOff   = "public_link_off"
	ActionHistoryRestore  = "history_restore"
	ActionLibraryAdd      = "library_add"
	ActionLibraryDelete   = "library_delete"
	ActionWhitelistAdd    = "whitelist_add"
	ActionWhitelistRemove = "whitelist_remove"
	ActionExportAll       = "export_all"
	ActionLinkOptions     = "public_link_options"
	ActionChannelAdd      = "channel_add"
	ActionChannelDelete   = "channel_delete"
	ActionChannelTest     = "channel_test"
	ActionReviewRequest   = "review_request"
	ActionReviewDecide    = "review_decide"
	ActionSitePublish     = "site_publish"
	ActionSiteUnpublish   = "site_unpublish"
	ActionSiteAdd         = "site_add"
	ActionSiteRemove      = "site_remove"
	ActionGroupAdd        = "group_add"
	ActionGroupDelete     = "group_delete"
	ActionGroupMemberAdd  = "group_member_add"
	ActionGroupMemberDel  = "group_member_remove"
	ActionWorkspaceAdd    = "workspace_add"
	ActionWorkspaceDelete = "workspace_delete"
	ActionWorkspaceMember = "workspace_member_add"
	ActionWorkspaceMemDel = "workspace_member_remove"
	ActionWorkspaceMove   = "workspace_move"
	ActionGuestInvite     = "guest_invite"
	ActionGuestRevoke     = "guest_revoke"
	ActionGuestRevokeAll  = "guest_revoke_all"
	ActionQuotaSet        = "quota_set"
	ActionQuotaReset      = "quota_reset"
	ActionQuotaDefault    = "quota_default"
	ActionTrashDays       = "trash_days"
	ActionRetention       = "workspace_retention"
	ActionRetentionTrash  = "retention_trash"
	ActionTreeMove        = "tree_move"
	ActionTreeInherit     = "tree_inherit"

	Retention    = 365 * 24 * time.Hour
	defaultLimit = 500
)

// Labels names every action in the UI, in display order.
var Labels = []struct{ Action, Label string }{
	{ActionCreate, "Tạo trang"},
	{"copy", "Tạo bản sao của trang"},
	{ActionPublish, "Đăng phiên bản"},
	{"version_delete", "Xoá phiên bản cũ"},
	{ActionRename, "Đổi tên"},
	{ActionDelete, "Chuyển vào thùng rác"},
	{ActionRestore, "Khôi phục từ thùng rác"},
	{ActionShare, "Chia sẻ"},
	{"access_refuse", "Từ chối yêu cầu xin quyền"},
	{"read_ask", "Nhờ xác nhận đã đọc"},
	{"read_confirm", "Xác nhận đã đọc"},
	{"read_remind", "Nhắc người chưa đọc"},
	{"freshness_set", "Đặt ngày xem lại"},
	{"freshness_confirm", "Xác nhận nội dung vẫn đúng"},
	{"freshness_clear", "Bỏ ngày xem lại"},
	{"lock", "Chốt trang"},
	{"unlock", "Mở chốt trang"},
	{"lock_editors", "Bật hoặc tắt quyền chốt của người sửa"},
	{"attachment_add", "Thêm tệp đính kèm"},
	{"attachment_delete", "Xoá tệp đính kèm"},
	{"attachments_public", "Bật hoặc tắt tệp đính kèm công khai"},
	{"owner_change", "Chuyển chủ trang"},
	{ActionUnshare, "Bỏ chia sẻ"},
	{ActionTeamAccess, "Quyền cả nhóm"},
	{ActionPublicLinkOn, "Bật liên kết công khai"},
	{ActionPublicLinkOff, "Tắt liên kết công khai"},
	{ActionLinkOptions, "Đổi tuỳ chọn liên kết công khai"},
	{ActionHistoryRestore, "Khôi phục bản lưu"},
	{"draft_publish", "Xuất bản bản nháp riêng"},
	{"poll_clear", "Xoá mọi phiếu của một bình chọn"},
	{"poll_close", "Đóng một bình chọn đã có phiếu"},
	{ActionLibraryAdd, "Thêm vào thư viện"},
	{ActionLibraryDelete, "Xoá khỏi thư viện"},
	{ActionWhitelistAdd, "Thêm thành viên"},
	{ActionWhitelistRemove, "Xoá thành viên"},
	{"passkey_login", "Đăng nhập bằng passkey"},
	{"passkey_add", "Thêm passkey"},
	{"passkey_remove", "Gỡ passkey"},
	{"passkey_clone", "Từ chối passkey có thể đã bị sao chép"},
	{"session_end", "Kết thúc một phiên đăng nhập"},
	{"session_end_others", "Kết thúc mọi phiên đăng nhập khác"},
	{"session_end_all", "Kết thúc mọi phiên của một thành viên"},
	{ActionExportAll, "Tải tất cả trang"},
	{ActionChannelAdd, "Thêm kênh thông báo"},
	{ActionChannelDelete, "Xoá kênh thông báo"},
	{ActionChannelTest, "Gửi thử kênh thông báo"},
	{ActionReviewRequest, "Gửi yêu cầu duyệt"},
	{ActionReviewDecide, "Duyệt trang"},
	{"approval_steps", "Đổi bước duyệt của biểu mẫu"},
	{"approval_decide", "Duyệt hoặc từ chối yêu cầu"},
	{"approval_withdraw", "Rút yêu cầu"},
	{"approval_replace", "Thay người duyệt"},
	{"quiz_key", "Đổi cách chấm điểm của biểu mẫu"},
	{"quiz_mark", "Chấm tay một câu trả lời"},
	{"quiz_remark", "Chấm lại các câu trả lời"},
	{ActionSitePublish, "Xuất bản trang web"},
	{ActionSiteUnpublish, "Ngừng xuất bản trang web"},
	{ActionSiteAdd, "Thêm vào trang web"},
	{ActionSiteRemove, "Gỡ khỏi trang web"},
	{ActionGroupAdd, "Tạo nhóm"},
	{ActionGroupDelete, "Xoá nhóm"},
	{ActionGroupMemberAdd, "Thêm người vào nhóm"},
	{ActionGroupMemberDel, "Bỏ người khỏi nhóm"},
	{ActionWorkspaceAdd, "Tạo không gian làm việc"},
	{ActionWorkspaceDelete, "Xoá không gian làm việc"},
	{ActionWorkspaceMember, "Thêm thành viên không gian"},
	{ActionWorkspaceMemDel, "Bỏ thành viên không gian"},
	{ActionWorkspaceMove, "Chuyển trang sang không gian khác"},
	{ActionGuestInvite, "Mời khách"},
	{ActionGuestRevoke, "Thu hồi lời mời khách"},
	{ActionGuestRevokeAll, "Thu hồi mọi lời mời của khách"},
	{ActionQuotaSet, "Đặt hạn mức dung lượng"},
	{ActionQuotaReset, "Đưa hạn mức dung lượng về mặc định"},
	{ActionQuotaDefault, "Đặt hạn mức dung lượng mặc định"},
	{ActionTrashDays, "Đổi thời gian giữ thùng rác"},
	{ActionRetention, "Đổi chính sách lưu giữ không gian"},
	{ActionRetentionTrash, "Chuyển vào thùng rác theo chính sách lưu giữ"},
	{ActionTreeMove, "Đổi trang cha"},
	{ActionTreeInherit, "Kế thừa quyền từ trang cha"},
	{"glossary_add", "Thêm thuật ngữ vào từ điển"},
	{"glossary_edit", "Sửa thuật ngữ trong từ điển"},
	{"glossary_delete", "Xoá thuật ngữ khỏi từ điển"},
	{"goal_add", "Tạo mục tiêu"},
	{"goal_edit", "Sửa mục tiêu"},
	{"goal_delete", "Xoá mục tiêu"},
	{"goal_bind", "Lấy số của mục tiêu từ một trang"},
	{"goal_unbind", "Ngừng lấy số của mục tiêu từ một trang"},
	{"goal_reopen", "Mở lại mục tiêu của quý đã đóng"},
	{"path_add", "Tạo lộ trình đọc"},
	{"path_edit", "Sửa lộ trình đọc"},
	{"path_delete", "Xoá lộ trình đọc"},
	{"path_assign", "Giao lộ trình đọc"},
	{"path_unassign", "Bớt người khỏi lộ trình đọc"},
	{"path_lead", "Đổi người phụ trách lộ trình đọc"},
	{"time_off_edit", "Đổi ngày vắng của người khác"},
	{"holiday_add", "Thêm ngày nghỉ của đội"},
	{"holiday_delete", "Xoá ngày nghỉ của đội"},
	{"event_add", "Tạo sự kiện"},
	{"event_edit", "Sửa sự kiện"},
	{"event_delete", "Sự kiện không còn trên lịch nhóm"},
}

func Label(action string) string {
	for _, l := range Labels {
		if l.Action == action {
			return l.Label
		}
	}
	return action
}

type Log struct {
	db  *sql.DB
	now func() time.Time
}

func New(db *sql.DB, now func() time.Time) *Log { return &Log{db: db, now: now} }

// Record stores one entry; a failure is only logged so it never fails the audited action.
func (l *Log) Record(ctx context.Context, actorID int64, action, pageID string, details map[string]any) {
	b := []byte("{}")
	if len(details) > 0 {
		var err error
		if b, err = json.Marshal(details); err != nil {
			log.Printf("audit %s: %v", action, err)
			return
		}
	}
	if _, err := l.db.ExecContext(context.WithoutCancel(ctx), `INSERT INTO audit_log(at, actor_id, action, page_id, details)
		VALUES (?, ?, ?, ?, ?)`, l.now().Unix(), actorID, action, pageID, string(b)); err != nil {
		log.Printf("audit %s: %v", action, err)
	}
}

type Entry struct {
	At                    time.Time
	ActorEmail, ActorName string
	Action, PageID        string
	Details               string
}

func (e Entry) Label() string { return Label(e.Action) }

// Filter keeps entries matching every set field; From is inclusive and To exclusive.
type Filter struct {
	ActorEmail, Action, PageID string
	From, To                   time.Time
	Limit                      int
}

func (l *Log) List(ctx context.Context, f Filter) ([]Entry, error) {
	var where []string
	var args []any
	add := func(cond string, v any) { where, args = append(where, cond), append(args, v) }
	if f.ActorEmail != "" {
		add("u.email = ?", strings.ToLower(strings.TrimSpace(f.ActorEmail)))
	}
	if f.Action != "" {
		add("a.action = ?", f.Action)
	}
	if f.PageID != "" {
		add("a.page_id = ?", f.PageID)
	}
	if !f.From.IsZero() {
		add("a.at >= ?", f.From.Unix())
	}
	if !f.To.IsZero() {
		add("a.at < ?", f.To.Unix())
	}
	q := `SELECT a.at, coalesce(u.email, ''), coalesce(u.name, ''), a.action, a.page_id, a.details
		FROM audit_log a LEFT JOIN users u ON u.id = a.actor_id`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	if f.Limit <= 0 {
		f.Limit = defaultLimit
	}
	rows, err := l.db.QueryContext(ctx, q+" ORDER BY a.at DESC, a.id DESC LIMIT ?", append(args, f.Limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Entry
	for rows.Next() {
		var e Entry
		var at int64
		if err := rows.Scan(&at, &e.ActorEmail, &e.ActorName, &e.Action, &e.PageID, &e.Details); err != nil {
			return nil, err
		}
		e.At = time.Unix(at, 0).UTC()
		out = append(out, e)
	}
	return out, rows.Err()
}

// Purge drops entries older than Retention before now.
func (l *Log) Purge(ctx context.Context, now time.Time) (int64, error) {
	res, err := l.db.ExecContext(ctx, `DELETE FROM audit_log WHERE at < ?`, now.Add(-Retention).Unix())
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
