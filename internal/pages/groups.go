package pages

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"strings"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"teampages/internal/auth"
)

const maxGroupNameRunes = 60

// Member is a user in a group or workspace.
type Member struct {
	ID          int64
	Email, Name string
}

type Group struct {
	ID      int64
	Name    string
	Members []Member
}

// GroupShare is a page's grant to a group.
type GroupShare struct {
	GroupID int64
	Name    string
	Role    Role
}

func requireAdmin(u auth.User) error {
	if !u.IsAdmin {
		return ErrForbidden
	}
	return nil
}

func validGroupName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if c := utf8.RuneCountInString(n); c == 0 || c > maxGroupNameRunes {
		return "", fmt.Errorf("%w: tên từ 1 đến %d ký tự", ErrInvalid, maxGroupNameRunes)
	}
	return n, nil
}

func (s *Service) insertNamed(ctx context.Context, u auth.User, table, name string) (int64, string, error) {
	if err := requireAdmin(u); err != nil {
		return 0, "", err
	}
	name, err := validGroupName(name)
	if err != nil {
		return 0, "", err
	}
	var id int64
	err = s.db.QueryRowContext(ctx, `INSERT INTO `+table+`(name, created_at) VALUES (?, ?) RETURNING id`, name, s.now().Unix()).Scan(&id)
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_UNIQUE {
		return 0, "", fmt.Errorf("%w: tên %q đã có", ErrInvalid, name)
	}
	return id, name, err
}

func (s *Service) CreateGroup(ctx context.Context, u auth.User, name string) (Group, error) {
	id, name, err := s.insertNamed(ctx, u, "user_groups", name)
	if err != nil {
		return Group{}, err
	}
	s.audit(ctx, u.ID, "group_add", "", map[string]any{"group": id, "name": name})
	return Group{ID: id, Name: name, Members: []Member{}}, nil
}

func (s *Service) DeleteGroup(ctx context.Context, u auth.User, id int64) error {
	if err := requireAdmin(u); err != nil {
		return err
	}
	affected, err := s.groupPages(ctx, id)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM user_groups WHERE id = ?`, id)
	if err := rowsOrNotFound(res, err); err != nil {
		return err
	}
	s.accessChangedAll(affected)
	s.audit(ctx, u.ID, "group_delete", "", map[string]any{"group": id})
	return nil
}

func rowsOrNotFound(res sql.Result, err error) error {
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
	return nil
}

func (s *Service) requireUser(ctx context.Context, userID int64) error {
	if _, err := s.users.UserByID(ctx, userID); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: người dùng %d chưa đăng nhập lần nào", ErrInvalid, userID)
	} else if err != nil {
		return err
	}
	return nil
}

func (s *Service) groupExists(ctx context.Context, id int64) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_groups WHERE id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: nhóm %d không tồn tại", ErrInvalid, id)
	}
	return nil
}

func (s *Service) AddGroupMember(ctx context.Context, u auth.User, groupID, userID int64) error {
	if err := requireAdmin(u); err != nil {
		return err
	}
	if err := s.groupExists(ctx, groupID); err != nil {
		return err
	}
	if err := s.requireUser(ctx, userID); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO user_group_members(group_id, user_id) VALUES (?, ?)`, groupID, userID); err != nil {
		return err
	}
	s.groupChanged(ctx, groupID)
	s.audit(ctx, u.ID, "group_member_add", "", map[string]any{"group": groupID, "user": userID})
	return nil
}

func (s *Service) RemoveGroupMember(ctx context.Context, u auth.User, groupID, userID int64) error {
	if err := requireAdmin(u); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM user_group_members WHERE group_id = ? AND user_id = ?`, groupID, userID); err != nil {
		return err
	}
	s.groupChanged(ctx, groupID)
	s.audit(ctx, u.ID, "group_member_remove", "", map[string]any{"group": groupID, "user": userID})
	return nil
}

func (s *Service) groupChanged(ctx context.Context, groupID int64) {
	ids, err := s.groupPages(ctx, groupID)
	if err != nil {
		log.Printf("group %d: %v", groupID, err)
		return
	}
	s.accessChangedAll(ids)
}

func (s *Service) groupPages(ctx context.Context, groupID int64) ([]string, error) {
	return s.pageIDs(ctx, `SELECT page_id FROM page_group_shares WHERE group_id = ?
		UNION SELECT p.id FROM pages p JOIN workspace_members w ON w.workspace_id = p.workspace_id WHERE w.group_id = ?`, groupID, groupID)
}

func (s *Service) pageIDs(ctx context.Context, q string, args ...any) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (s *Service) accessChangedAll(ids []string) {
	for _, id := range ids {
		s.accessChanged(id)
	}
}

// Groups lists every group with its members, by name.
func (s *Service) Groups(ctx context.Context) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, g.name, u.id, u.email, u.name FROM user_groups g
		LEFT JOIN user_group_members m ON m.group_id = g.id LEFT JOIN users u ON u.id = m.user_id
		ORDER BY g.name, g.id, u.email`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		var id int64
		var name string
		var uid sql.NullInt64
		var email, uname sql.NullString
		if err := rows.Scan(&id, &name, &uid, &email, &uname); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != id {
			out = append(out, Group{ID: id, Name: name, Members: []Member{}})
		}
		if uid.Valid {
			g := &out[len(out)-1]
			g.Members = append(g.Members, Member{uid.Int64, email.String, uname.String})
		}
	}
	return out, rows.Err()
}

func (s *Service) ListGroupShares(ctx context.Context, u auth.User, id string) ([]GroupShare, error) {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT g.id, g.name, s.role FROM page_group_shares s JOIN user_groups g ON g.id = s.group_id
		WHERE s.page_id = ? ORDER BY g.name`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupShare{}
	for rows.Next() {
		var gs GroupShare
		var role sql.NullString
		if err := rows.Scan(&gs.GroupID, &gs.Name, &role); err != nil {
			return nil, err
		}
		gs.Role = roleOrNone(role)
		out = append(out, gs)
	}
	return out, rows.Err()
}

// SetGroupShare grants a group view or edit on a page the user owns; RoleNone removes the grant.
func (s *Service) SetGroupShare(ctx context.Context, u auth.User, id string, groupID int64, r Role) error {
	if r == RoleNone {
		if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
			return err
		}
		if err := s.asOwner(ctx, u, id, `DELETE FROM page_group_shares WHERE page_id = ? AND group_id = ?`, id, groupID); err != nil {
			return err
		}
		s.accessChanged(id)
		s.audit(ctx, u.ID, "unshare", id, map[string]any{"group": groupID})
		return nil
	}
	return s.shareGroup(ctx, u, id, groupID, r, nil, func(*sql.Tx) error { return nil })
}

func (s *Service) shareGroup(ctx context.Context, u auth.User, id string, groupID int64, r Role, accept func(*AudienceError) error, first func(*sql.Tx) error) error {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return err
	}
	if r != RoleView && r != RoleEdit {
		return fmt.Errorf("%w: cannot share as %v", ErrInvalid, r)
	}
	if err := s.groupExists(ctx, groupID); err != nil {
		return err
	}
	var added int64
	give := shareWith(ctx, id, ShareTarget{Group: groupID}, r, &added)
	if _, err := s.changeAudience(ctx, u, id, accept, nil, func(tx *sql.Tx) error {
		if err := first(tx); err != nil {
			return err
		}
		return give(tx)
	}); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "share", id, map[string]any{"group": groupID, "role": r.String()})
	if added > 0 {
		s.notifyGroupShare(ctx, id, u, groupID)
	}
	return nil
}

func (s *Service) notifyGroupShare(ctx context.Context, id string, actor auth.User, groupID int64) {
	gs, err := s.Groups(ctx)
	if err != nil {
		log.Printf("group share %s: %v", id, err)
		return
	}
	for _, g := range gs {
		if g.ID != groupID {
			continue
		}
		for _, m := range g.Members {
			if m.ID != actor.ID {
				s.shared(ctx, id, actor, m.Email)
			}
		}
	}
}
