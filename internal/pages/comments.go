package pages

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/i18n"
)

const maxCommentRunes = 2000

type Comment struct {
	ID          int64
	AuthorEmail string
	AuthorName  string
	Body        string
	CreatedAt   time.Time
	CanDelete   bool // for the viewing user: their own comment, or any comment on their page
	Guest       bool
	Hidden      bool
	Bot         string
	Reactions   []Reaction
}

// ListComments returns the page's comments, oldest first.
func (s *Service) ListComments(ctx context.Context, u auth.User, id string) ([]Comment, error) {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, u.email, u.name, c.user_id, c.body, c.created_at, c.bot_name
		FROM page_comments c JOIN users u ON u.id = c.user_id WHERE c.page_id = ? ORDER BY c.id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Comment
	for rows.Next() {
		var c Comment
		var author, created int64
		if err := rows.Scan(&c.ID, &c.AuthorEmail, &c.AuthorName, &author, &c.Body, &created, &c.Bot); err != nil {
			return nil, err
		}
		c.CreatedAt = time.Unix(created, 0).UTC()
		c.CanDelete = author == u.ID || p.MyRole == RoleOwner
		if u.External && author != u.ID {
			c.AuthorEmail = cmp.Or(c.AuthorName, "Thành viên")
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	reacts, err := s.commentReactions(ctx, u.ID, id)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Reactions = reacts[out[i].ID]
		if out[i].Reactions == nil {
			out[i].Reactions = emptyReactions()
		}
	}
	guests, err := s.guestComments(ctx, id, true)
	if err != nil {
		return nil, err
	}
	for i := range guests {
		guests[i].CanDelete = p.MyRole >= RoleEdit
	}
	return mergeComments(out, guests), nil
}

func mergeComments(members, guests []Comment) []Comment {
	out := append(members, guests...)
	slices.SortStableFunc(out, func(a, b Comment) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return out
}

// AddComment lets anyone who can view the page comment on it.
func (s *Service) AddComment(ctx context.Context, u auth.User, id, body string) (Comment, error) {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return Comment{}, err
	}
	if p.DeletedAt != nil {
		return Comment{}, ErrNotFound
	}
	if p.ViewOnly {
		return Comment{}, ErrForbidden
	}
	body = strings.TrimSpace(body)
	if n := utf8.RuneCountInString(body); n == 0 || n > maxCommentRunes {
		return Comment{}, fmt.Errorf("%w: comment must be 1-%d characters", ErrInvalid, maxCommentRunes)
	}
	c := Comment{AuthorEmail: u.Email, AuthorName: u.Name, Body: body, CreatedAt: time.Unix(s.now().Unix(), 0).UTC(), CanDelete: true}
	err = s.db.QueryRowContext(ctx, `INSERT INTO page_comments(page_id, user_id, body, created_at) VALUES (?, ?, ?, ?) RETURNING id`,
		id, u.ID, body, c.CreatedAt.Unix()).Scan(&c.ID)
	if err != nil {
		return Comment{}, err
	}
	s.indexChanged(id)
	if s.onComment != nil {
		s.onComment(id, u, c)
	}
	return c, nil
}

// DeleteAnyComment deletes a comment of a member or, with guest true, of a guest. The two kinds count their ids apart, so without
// guest an id that a guest comment also has is refused to who could delete either.
func (s *Service) DeleteAnyComment(ctx context.Context, u auth.User, id string, commentID int64, guest *bool) error {
	if guest != nil && *guest {
		return s.DeleteGuestComment(ctx, u, id, commentID)
	}
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return err
	}
	if guest == nil && p.MyRole >= RoleEdit {
		var both bool
		if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page_guest_comments WHERE id = ? AND page_id = ?)`, commentID, id).Scan(&both); err != nil {
			return err
		}
		if both {
			return i18n.Wrap(ErrInvalid, "số này là của một bình luận của khách và có thể cũng là của một bình luận của thành viên; gửi thêm guest true để xoá bình luận của khách, hoặc false để xoá bình luận của thành viên")
		}
	}
	return s.DeleteComment(ctx, u, id, commentID)
}

// DeleteComment removes the author's own comment, or any comment for the page owner.
// A comment the user may not delete is reported as ErrNotFound.
func (s *Service) DeleteComment(ctx context.Context, u auth.User, id string, commentID int64) error {
	if _, err := s.authorize(ctx, u, id, RoleView); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM page_comments WHERE id = ?1 AND page_id = ?2
		AND (user_id = ?3 OR EXISTS (SELECT 1 FROM pages WHERE id = ?2 AND owner_id = ?3))`, commentID, id, u.ID)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	s.indexChanged(id)
	return nil
}
