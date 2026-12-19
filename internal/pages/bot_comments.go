package pages

import (
	"cmp"
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
)

// AddBotComment stores a reply a bot wrote for u (who must be able to view the page), signed as name; it fires no comment hooks.
func (s *Service) AddBotComment(ctx context.Context, u auth.User, id, name, body string) (Comment, error) {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return Comment{}, err
	}
	if p.DeletedAt != nil {
		return Comment{}, ErrNotFound
	}
	body = strings.TrimSpace(body)
	if n := utf8.RuneCountInString(body); n == 0 || n > maxCommentRunes {
		return Comment{}, fmt.Errorf("%w: comment must be 1-%d characters", ErrInvalid, maxCommentRunes)
	}
	c := Comment{AuthorEmail: u.Email, AuthorName: u.Name, Body: body, Bot: name, CreatedAt: time.Unix(s.now().Unix(), 0).UTC(), CanDelete: true}
	err = s.db.QueryRowContext(ctx, `INSERT INTO page_comments(page_id, user_id, body, created_at, bot_name) VALUES (?, ?, ?, ?, ?) RETURNING id`,
		id, u.ID, body, c.CreatedAt.Unix(), name).Scan(&c.ID)
	if err != nil {
		return Comment{}, err
	}
	s.indexChanged(id)
	return c, nil
}

// SetBotComment replaces the text of the bot reply commentID on page id; a member's own comment is never touched.
func (s *Service) SetBotComment(ctx context.Context, id string, commentID int64, body string) error {
	body = strings.TrimSpace(body)
	if n := utf8.RuneCountInString(body); n == 0 || n > maxCommentRunes {
		return fmt.Errorf("%w: comment must be 1-%d characters", ErrInvalid, maxCommentRunes)
	}
	res, err := s.db.ExecContext(ctx, `UPDATE page_comments SET body = ? WHERE id = ? AND page_id = ? AND bot_name IS NOT NULL AND bot_name != ''`, body, commentID, id)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n == 0 {
		return cmp.Or(err, ErrNotFound)
	}
	s.indexChanged(id)
	return nil
}
