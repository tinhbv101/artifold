package pages

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"

	"teampages/internal/auth"
)

type Workspace struct {
	ID     int64
	Name   string
	Users  []Member
	Groups []Group
}

func (s *Service) CreateWorkspace(ctx context.Context, u auth.User, name string) (Workspace, error) {
	id, name, err := s.insertNamed(ctx, u, "workspaces", name)
	if err != nil {
		return Workspace{}, err
	}
	s.audit(ctx, u.ID, "workspace_add", "", map[string]any{"workspace": id, "name": name})
	return Workspace{ID: id, Name: name, Users: []Member{}, Groups: []Group{}}, nil
}

// DeleteWorkspace refuses while any page, trashed or not, is still in it, so no page silently widens to the whole team.
func (s *Service) DeleteWorkspace(ctx context.Context, u auth.User, id int64) error {
	if err := requireAdmin(u); err != nil {
		return err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM pages WHERE workspace_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: không gian còn %d trang, hãy chuyển chúng ra trước", ErrInvalid, n)
	}
	res, err := s.db.ExecContext(ctx, `DELETE FROM workspaces WHERE id = ?`, id)
	if err := rowsOrNotFound(res, err); err != nil {
		return err
	}
	s.audit(ctx, u.ID, "workspace_delete", "", map[string]any{"workspace": id})
	return nil
}

// AddWorkspaceMember adds exactly one of a user or a group to a workspace.
func (s *Service) AddWorkspaceMember(ctx context.Context, u auth.User, wsID, userID, groupID int64) error {
	if err := requireAdmin(u); err != nil {
		return err
	}
	user, group, err := memberArgs(userID, groupID)
	if err != nil {
		return err
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM workspaces WHERE id = ?`, wsID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	if user.Valid {
		err = s.requireUser(ctx, userID)
	} else {
		err = s.groupExists(ctx, groupID)
	}
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO workspace_members(workspace_id, user_id, group_id) VALUES (?, ?, ?)`,
		wsID, user, group); err != nil {
		return err
	}
	s.workspaceChanged(ctx, wsID)
	s.audit(ctx, u.ID, "workspace_member_add", "", map[string]any{"workspace": wsID, "user": userID, "group": groupID})
	return nil
}

func (s *Service) RemoveWorkspaceMember(ctx context.Context, u auth.User, wsID, userID, groupID int64) error {
	if err := requireAdmin(u); err != nil {
		return err
	}
	user, group, err := memberArgs(userID, groupID)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM workspace_members WHERE workspace_id = ? AND user_id IS ? AND group_id IS ?`,
		wsID, user, group); err != nil {
		return err
	}
	s.workspaceChanged(ctx, wsID)
	s.audit(ctx, u.ID, "workspace_member_remove", "", map[string]any{"workspace": wsID, "user": userID, "group": groupID})
	return nil
}

func memberArgs(userID, groupID int64) (sql.NullInt64, sql.NullInt64, error) {
	if (userID > 0) == (groupID > 0) {
		return sql.NullInt64{}, sql.NullInt64{}, fmt.Errorf("%w: chọn một người hoặc một nhóm", ErrInvalid)
	}
	return sql.NullInt64{Int64: userID, Valid: userID > 0}, sql.NullInt64{Int64: groupID, Valid: groupID > 0}, nil
}

func (s *Service) workspaceChanged(ctx context.Context, wsID int64) {
	ids, err := s.pageIDs(ctx, `SELECT id FROM pages WHERE workspace_id = ?`, wsID)
	if err != nil {
		log.Printf("workspace %d: %v", wsID, err)
		return
	}
	s.accessChangedAll(ids)
}

func (s *Service) isWorkspaceMember(ctx context.Context, userID, wsID int64) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM workspace_users WHERE workspace_id = ? AND user_id = ?)`,
		wsID, userID).Scan(&ok)
	return ok, err
}

// Workspaces lists the workspaces u belongs to, or all of them for the admin, with their direct members and groups.
func (s *Service) Workspaces(ctx context.Context, u auth.User) ([]Workspace, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT w.id, w.name, COALESCE(m.user_id, 0), COALESCE(us.email, ''), COALESCE(us.name, ''),
		COALESCE(m.group_id, 0), COALESCE(g.name, '')
		FROM workspaces w LEFT JOIN workspace_members m ON m.workspace_id = w.id
		LEFT JOIN users us ON us.id = m.user_id LEFT JOIN user_groups g ON g.id = m.group_id
		WHERE ? OR w.id IN (SELECT workspace_id FROM workspace_users WHERE user_id = ?)
		ORDER BY w.name, w.id, g.name, us.email`, u.IsAdmin, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workspace{}
	for rows.Next() {
		var w Workspace
		var m Member
		var g Group
		if err := rows.Scan(&w.ID, &w.Name, &m.ID, &m.Email, &m.Name, &g.ID, &g.Name); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != w.ID {
			w.Users, w.Groups = []Member{}, []Group{}
			out = append(out, w)
		}
		last := &out[len(out)-1]
		if m.ID != 0 {
			last.Users = append(last.Users, m)
		}
		if g.ID != 0 {
			last.Groups = append(last.Groups, g)
		}
	}
	return out, rows.Err()
}

// MoveToWorkspace puts a page the user owns into a workspace they belong to, or out of any with wsID 0. A move that
// opens the page to more people needs confirm, as in SetParent.
func (s *Service) MoveToWorkspace(ctx context.Context, u auth.User, id string, wsID int64, confirm string) error {
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return err
	}
	var ws sql.NullInt64
	if wsID != 0 {
		ok, err := s.isWorkspaceMember(ctx, u.ID, wsID)
		if err != nil {
			return err
		}
		if !ok {
			return ErrForbidden
		}
		ws = sql.NullInt64{Int64: wsID, Valid: true}
	}
	var detached []string
	if wsID != p.WorkspaceID {
		if detached, err = s.detachedBy(ctx, id); err != nil {
			return err
		}
	}
	g, err := s.changeAudience(ctx, u, id, confirmedBy(confirm), nil, func(tx *sql.Tx) error {
		if wsID != p.WorkspaceID {
			if _, err := tx.ExecContext(ctx, `UPDATE pages SET parent_id = NULL WHERE parent_id = ?1 OR id = ?1`, id); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE pages SET workspace_id = ?,
			folder_id = CASE WHEN folder_id IN (SELECT id FROM folders WHERE workspace_id IS ? OR workspace_id IS NULL) THEN folder_id END
			WHERE id = ?`, ws, ws, id); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM retention_warnings WHERE page_id = ?`, id)
		return err
	})
	if err != nil {
		return err
	}
	for _, d := range detached {
		s.accessChanged(d)
	}
	s.audit(ctx, u.ID, "workspace_move", id, g.audit(map[string]any{"from": p.WorkspaceID, "to": wsID}))
	return nil
}

// CreateWorkspaceFolder creates a folder; with wsID set only members may create it and a child shares its parent's workspace.
func (s *Service) CreateWorkspaceFolder(ctx context.Context, u auth.User, name string, parentID, wsID int64) (Folder, error) {
	if parentID != 0 {
		var parentWS sql.NullInt64
		err := s.db.QueryRowContext(ctx, `SELECT workspace_id FROM folders WHERE id = ?`, parentID).Scan(&parentWS)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Folder{}, err
		}
		if err == nil && parentWS.Int64 != wsID {
			return Folder{}, fmt.Errorf("%w: thư mục con phải cùng không gian với thư mục cha", ErrInvalid)
		}
	}
	if wsID != 0 {
		ok, err := s.isWorkspaceMember(ctx, u.ID, wsID)
		if err != nil {
			return Folder{}, err
		}
		if !ok {
			return Folder{}, ErrForbidden
		}
	}
	return s.createFolder(ctx, u, name, parentID, wsID)
}
