package pages

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
)

// AttachmentComment is a comment pinned to a rectangle on one page of an attachment; replies share their root's pin.
// X, Y, W and H are fractions of the page's width and height.
type AttachmentComment struct {
	ID, ParentID, AttachmentID, UserID int64
	Author                             string
	PageNo                             int
	X, Y, W, H                         float64
	Body                               string
	CreatedAt                          time.Time
	Mine, CanDelete                    bool
}

// AttachmentCommentIn is a new comment; a reply sets ParentID and leaves the pin empty.
type AttachmentCommentIn struct {
	ParentID   int64
	PageNo     int
	X, Y, W, H float64
	Body       string
}

const maxAttachmentPages = 100000

// OnAttachmentComment registers fn to run after an attachment comment is stored, with earlier authors in its thread.
func (s *Service) OnAttachmentComment(fn func(pageID string, actor auth.User, c AttachmentComment, participants []int64)) {
	s.onAttachmentComment = fn
}

func (s *Service) attachmentMember(ctx context.Context, userID int64, pageID string, attID int64) (auth.User, Page, error) {
	p, err := s.Access(ctx, userID, pageID)
	if err != nil {
		return auth.User{}, Page{}, err
	}
	if _, err := s.attachment(ctx, pageID, attID); err != nil {
		return auth.User{}, Page{}, err
	}
	u, err := s.users.UserByID(ctx, userID)
	return u, p, err
}

func validPin(in AttachmentCommentIn) bool {
	in01 := func(v float64) bool { return v >= 0 && v <= 1 }
	return in.PageNo >= 1 && in.PageNo <= maxAttachmentPages && in01(in.X) && in01(in.Y) && in.W > 0 && in.H > 0 &&
		in.X+in.W <= 1+1e-9 && in.Y+in.H <= 1+1e-9
}

// AttachmentComments lists an attachment's comments, oldest first, for a member who can view the page.
func (s *Service) AttachmentComments(ctx context.Context, userID int64, pageID string, attID int64) ([]AttachmentComment, error) {
	_, p, err := s.attachmentMember(ctx, userID, pageID, attID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, coalesce(c.parent_id, 0), c.user_id, coalesce(u.name, ''), c.page_no, c.x, c.y, c.w, c.h, c.body, c.created_at
		FROM attachment_comments c LEFT JOIN users u ON u.id = c.user_id WHERE c.attachment_id = ? ORDER BY c.id`, attID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AttachmentComment{}
	for rows.Next() {
		c := AttachmentComment{AttachmentID: attID}
		var created int64
		if err := rows.Scan(&c.ID, &c.ParentID, &c.UserID, &c.Author, &c.PageNo, &c.X, &c.Y, &c.W, &c.H, &c.Body, &created); err != nil {
			return nil, err
		}
		c.CreatedAt = time.Unix(created, 0).UTC()
		c.Author = cmp.Or(c.Author, "Thành viên")
		c.Mine = c.UserID == userID
		c.CanDelete = c.Mine || p.MyRole >= RoleEdit
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddAttachmentComment stores a comment authored by userID, who must be able to comment on the page.
func (s *Service) AddAttachmentComment(ctx context.Context, userID int64, pageID string, attID int64, in AttachmentCommentIn) (AttachmentComment, error) {
	u, p, err := s.attachmentMember(ctx, userID, pageID, attID)
	if err != nil {
		return AttachmentComment{}, err
	}
	if p.ViewOnly {
		return AttachmentComment{}, ErrForbidden
	}
	body := strings.TrimSpace(in.Body)
	if n := utf8.RuneCountInString(body); n == 0 || n > maxCommentRunes {
		return AttachmentComment{}, fmt.Errorf("%w: bình luận phải có 1-%d ký tự", ErrInvalid, maxCommentRunes)
	}
	var participants []int64
	if in.ParentID != 0 {
		if in, participants, err = s.replyPin(ctx, attID, in); err != nil {
			return AttachmentComment{}, err
		}
	} else if !validPin(in) {
		return AttachmentComment{}, fmt.Errorf("%w: vùng ghim không hợp lệ", ErrInvalid)
	}
	c := AttachmentComment{ParentID: in.ParentID, AttachmentID: attID, UserID: u.ID, Author: cmp.Or(u.Name, "Thành viên"), PageNo: in.PageNo,
		X: in.X, Y: in.Y, W: in.W, H: in.H, Body: body, CreatedAt: time.Unix(s.now().Unix(), 0).UTC(), Mine: true, CanDelete: true}
	if err := s.db.QueryRowContext(ctx, `INSERT INTO attachment_comments(attachment_id, parent_id, user_id, page_no, x, y, w, h, body, created_at)
		VALUES (?, nullif(?, 0), ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, attID, c.ParentID, u.ID, c.PageNo, c.X, c.Y, c.W, c.H, body, c.CreatedAt.Unix()).Scan(&c.ID); err != nil {
		return AttachmentComment{}, err
	}
	if s.onAttachmentComment != nil {
		s.onAttachmentComment(pageID, u, c, participants)
	}
	return c, nil
}

// replyPin copies the root's pin into a reply and lists the thread's earlier authors.
func (s *Service) replyPin(ctx context.Context, attID int64, in AttachmentCommentIn) (AttachmentCommentIn, []int64, error) {
	var root int64
	err := s.db.QueryRowContext(ctx, `SELECT user_id, page_no, x, y, w, h FROM attachment_comments WHERE id = ? AND attachment_id = ? AND parent_id IS NULL`,
		in.ParentID, attID).Scan(&root, &in.PageNo, &in.X, &in.Y, &in.W, &in.H)
	if errors.Is(err, sql.ErrNoRows) {
		return in, nil, fmt.Errorf("%w: không tìm thấy luồng bình luận", ErrInvalid)
	}
	if err != nil {
		return in, nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT user_id FROM attachment_comments WHERE id = ?1 OR parent_id = ?1`, in.ParentID)
	if err != nil {
		return in, nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return in, nil, err
		}
		ids = append(ids, id)
	}
	return in, ids, rows.Err()
}

// DeleteAttachmentComment removes the author's own comment, or any for an editor; a root takes its replies.
func (s *Service) DeleteAttachmentComment(ctx context.Context, userID int64, pageID string, attID, id int64) error {
	_, p, err := s.attachmentMember(ctx, userID, pageID, attID)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM attachment_comments WHERE id = ? AND attachment_id = ? AND (user_id = ? OR ?)`,
		id, attID, userID, p.MyRole >= RoleEdit)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, ErrNotFound)
	}
	return nil
}
