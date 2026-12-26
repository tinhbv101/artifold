package notify

import (
	"context"
	"log"
	"slices"
	"strconv"
	"strings"
)

// Notes about form approvals; their Ref is "q" and the request id, and a result adds ":" and the status.
const (
	KindApproval       = "approval"
	KindApprovalResult = "approval_result"
	KindApprovalStuck  = "approval_stuck"
)

func approvalNote(kind string) bool {
	return kind == KindApproval || kind == KindApprovalResult || kind == KindApprovalStuck || kind == KindAccessRequest || kind == KindReadRequest || kind == KindReadReminder || kind == KindReviewDay || kind == KindRetentionLocked
}

// Approval stores one note for each of users who can view the form now. An approver is asked in the submitter's name.
func (s *Service) Approval(ctx context.Context, kind, pageID string, request int64, status string, actorID int64, users []int64) {
	viewers, err := s.pages.Viewers(ctx, pageID)
	if err != nil {
		log.Printf("notify approval %s: %v", pageID, err)
		return
	}
	ref := "q" + strconv.FormatInt(request, 10)
	if kind == KindApprovalResult {
		ref += ":" + status
	}
	var notes []Note
	for _, v := range viewers {
		if slices.Contains(users, v.ID) && (v.ID != actorID || kind == KindApprovalStuck) {
			notes = append(notes, Note{UserID: v.ID, ActorID: actorID, Kind: kind, PageID: pageID, Ref: ref})
		}
	}
	if err := s.insert(ctx, notes); err != nil {
		log.Printf("notify approval %s: %v", pageID, err)
	}
}

// ApprovalText is the phrase for a note about an approval, a request for access, a request to confirm reading, a review
// day or a stale locked page, with the actor as {0}; "" for any other note.
func ApprovalText(kind, ref string) string {
	switch {
	case kind == KindRetentionLocked:
		return "Lâu không được sửa nhưng đã chốt nên không vào thùng rác"
	case kind == KindReviewDay:
		return "Đến ngày xem lại trang bạn phụ trách"
	case kind == KindReadRequest:
		return "{0} nhờ bạn xác nhận đã đọc"
	case kind == KindReadReminder:
		return "Nhắc bạn xác nhận đã đọc"
	case kind == KindApproval:
		return "{0} gửi yêu cầu chờ bạn duyệt"
	case kind == KindAccessRequest:
		return "{0} xin quyền xem trang của bạn"
	case kind == KindApprovalStuck:
		return "Một yêu cầu không còn ai duyệt được, hãy chọn người thay"
	case kind == KindApprovalResult && strings.HasSuffix(ref, ":approved"):
		return "Yêu cầu của bạn đã được duyệt"
	case kind == KindApprovalResult:
		return "Yêu cầu của bạn bị từ chối"
	}
	return ""
}

// ApprovalPath is the app path of the request a note is about.
func ApprovalPath(ref string) string {
	if id, ok := strings.CutPrefix(ref, "x"); ok {
		return "/activity#access-" + id
	}
	id, _, _ := strings.Cut(strings.TrimPrefix(ref, "q"), ":")
	return "/approvals/" + id
}
