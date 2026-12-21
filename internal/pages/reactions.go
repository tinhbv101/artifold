package pages

import (
	"context"
	"fmt"
	"slices"

	"teampages/internal/auth"
)

// Reactions is the fixed emoji set comments can be reacted to with, in display order.
var Reactions = []string{"👍", "❤️", "😄", "🎉", "😮", "👀"}

type Reaction struct {
	Emoji string
	Count int
	Mine  bool
}

// ToggleReaction adds or removes the user's emoji on a member comment of a page they can view.
func (s *Service) ToggleReaction(ctx context.Context, u auth.User, id string, commentID int64, emoji string) error {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return err
	}
	if p.DeletedAt != nil {
		return ErrNotFound
	}
	if p.ViewOnly {
		return ErrForbidden
	}
	if !slices.Contains(Reactions, emoji) {
		return fmt.Errorf("%w: unknown reaction", ErrInvalid)
	}
	var ok bool
	if err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM page_comments WHERE id = ? AND page_id = ?)`, commentID, id).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM page_comment_reactions WHERE comment_id = ? AND user_id = ? AND emoji = ?`, commentID, u.ID, emoji)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO page_comment_reactions(comment_id, user_id, emoji) VALUES (?, ?, ?)`, commentID, u.ID, emoji)
	return err
}

func (s *Service) commentReactions(ctx context.Context, uid int64, id string) (map[int64][]Reaction, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT r.comment_id, r.emoji, COUNT(*), MAX(r.user_id = ?)
		FROM page_comment_reactions r JOIN page_comments c ON c.id = r.comment_id WHERE c.page_id = ? GROUP BY r.comment_id, r.emoji`, uid, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]Reaction{}
	for rows.Next() {
		var cid int64
		var r Reaction
		if err := rows.Scan(&cid, &r.Emoji, &r.Count, &r.Mine); err != nil {
			return nil, err
		}
		if out[cid] == nil {
			out[cid] = emptyReactions()
		}
		if i := slices.Index(Reactions, r.Emoji); i >= 0 {
			out[cid][i] = r
		}
	}
	return out, rows.Err()
}

func emptyReactions() []Reaction {
	out := make([]Reaction, len(Reactions))
	for i, e := range Reactions {
		out[i].Emoji = e
	}
	return out
}
