package pages

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
)

const (
	maxTags        = 20
	maxTagRunes    = 40
	maxFolderRunes = 60
	dateLayout     = time.DateOnly
)

var Kinds = []string{"board", "sheet", "design", "doc", "tasks", "form", "db", "dashboard", "plain"}

func ParseFilter(q url.Values) (ListFilter, error) {
	f := ListFilter{Tab: Tab(cmp.Or(q.Get("tab"), string(TabMine))), Query: strings.TrimSpace(q.Get("q")),
		Kind: q.Get("kind"), Owner: auth.NormalizeEmail(q.Get("owner")), Tag: normalizeTag(q.Get("tag")), Review: q.Get("review"),
		Parent: q.Get("parent")}
	if v := q.Get("workspace"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			return ListFilter{}, fmt.Errorf("%w: workspace %q", ErrInvalid, v)
		}
		f.Workspace = n
	}
	if v := q.Get("outdated"); v != "" {
		if v != "1" {
			return ListFilter{}, fmt.Errorf("%w: outdated %q", ErrInvalid, v)
		}
		f.Outdated = true
	}
	if v := q.Get("locked"); v != "" {
		if v != "1" {
			return ListFilter{}, fmt.Errorf("%w: locked %q", ErrInvalid, v)
		}
		f.Locked = true
	}
	if _, ok := tabWhere[f.Tab]; !ok {
		return ListFilter{}, fmt.Errorf("%w: tab %q", ErrInvalid, f.Tab)
	}
	if f.Kind != "" && !slices.Contains(Kinds, f.Kind) {
		return ListFilter{}, fmt.Errorf("%w: kind %q", ErrInvalid, f.Kind)
	}
	if f.Review != "" && !validReviewStatus(f.Review) {
		return ListFilter{}, fmt.Errorf("%w: review %q", ErrInvalid, f.Review)
	}
	if v := q.Get("folder"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 1 {
			return ListFilter{}, fmt.Errorf("%w: folder %q", ErrInvalid, v)
		}
		f.Folder = n
	}
	for key, at := range map[string]*time.Time{"updated_from": &f.From, "updated_to": &f.To} {
		if v := q.Get(key); v != "" {
			d, err := time.Parse(dateLayout, v)
			if err != nil {
				return ListFilter{}, fmt.Errorf("%w: %s must be YYYY-MM-DD", ErrInvalid, key)
			}
			*at = d
		}
	}
	return f, nil
}

func (f ListFilter) Values() url.Values {
	v := url.Values{}
	set := func(k, s string) {
		if s != "" {
			v.Set(k, s)
		}
	}
	set("tab", string(f.Tab))
	set("q", f.Query)
	set("kind", f.Kind)
	set("owner", f.Owner)
	set("tag", f.Tag)
	set("review", f.Review)
	set("parent", f.Parent)
	if f.Folder > 0 {
		v.Set("folder", strconv.FormatInt(f.Folder, 10))
	}
	if f.Workspace > 0 {
		v.Set("workspace", strconv.FormatInt(f.Workspace, 10))
	}
	if f.Outdated {
		v.Set("outdated", "1")
	}
	if f.Locked {
		v.Set("locked", "1")
	}
	if !f.From.IsZero() {
		v.Set("updated_from", f.From.Format(dateLayout))
	}
	if !f.To.IsZero() {
		v.Set("updated_to", f.To.Format(dateLayout))
	}
	return v
}

func (f ListFilter) Narrowed() bool {
	return f.Parent != "" || f.Kind != "" || f.Owner != "" || f.Tag != "" || f.Review != "" || f.Outdated || f.Locked || f.Folder > 0 || f.Workspace > 0 || !f.From.IsZero() || !f.To.IsZero()
}

func (f ListFilter) where(today string) (string, []any, error) {
	var sb strings.Builder
	var args []any
	switch {
	case f.Kind == "plain":
		sb.WriteString(` AND p.live_kind = ''`)
	case slices.Contains(Kinds, f.Kind):
		sb.WriteString(` AND p.live_kind = ?`)
		args = append(args, f.Kind)
	case f.Kind != "":
		return "", nil, fmt.Errorf("%w: kind %q", ErrInvalid, f.Kind)
	}
	if f.Owner != "" {
		sb.WriteString(` AND u.email = ?`)
		args = append(args, auth.NormalizeEmail(f.Owner))
	}
	if f.Tag != "" {
		sb.WriteString(` AND EXISTS (SELECT 1 FROM page_tags t WHERE t.page_id = p.id AND t.tag = ?)`)
		args = append(args, normalizeTag(f.Tag))
	}
	if f.Review != "" {
		sb.WriteString(` AND ` + reviewStatusExpr + ` = ?`)
		args = append(args, f.Review)
	}
	if f.Outdated {
		sb.WriteString(` AND ` + outdatedExpr)
		args = append(args, today)
	}
	if f.Locked {
		sb.WriteString(` AND p.locked_at IS NOT NULL`)
	}
	if f.Workspace > 0 {
		sb.WriteString(` AND p.workspace_id = ?`)
		args = append(args, f.Workspace)
	}
	if f.Parent != "" {
		sb.WriteString(` AND p.parent_id = ?`)
		args = append(args, f.Parent)
	}
	if f.Folder > 0 {
		sb.WriteString(` AND p.folder_id IN (SELECT id FROM folders WHERE id = ? OR parent_id = ?)`)
		args = append(args, f.Folder, f.Folder)
	}
	if !f.From.IsZero() {
		sb.WriteString(` AND p.updated_at >= ?`)
		args = append(args, f.From.Unix())
	}
	if !f.To.IsZero() {
		sb.WriteString(` AND p.updated_at < ?`)
		args = append(args, f.To.AddDate(0, 0, 1).Unix())
	}
	return sb.String(), args, nil
}

func (s *Service) attachOrganize(ctx context.Context, u auth.User, ps []Page) error {
	if len(ps) == 0 {
		return nil
	}
	b, err := json.Marshal(ids(ps))
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, COALESCE(p.folder_id, 0),
		(SELECT json_group_array(tag) FROM (SELECT tag FROM page_tags WHERE page_id = p.id ORDER BY tag)), `+reviewStatusExpr+`, `+outdatedExpr+`
		FROM pages p WHERE p.id IN (SELECT value FROM json_each(?))`, s.today(), string(b))
	if err != nil {
		return err
	}
	defer rows.Close()
	type extra struct {
		folder   int64
		tags     []string
		review   string
		outdated bool
	}
	byID := map[string]extra{}
	for rows.Next() {
		var id, tags string
		var x extra
		if err := rows.Scan(&id, &x.folder, &tags, &x.review, &x.outdated); err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(tags), &x.tags); err != nil {
			return err
		}
		byID[id] = x
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range ps {
		x := byID[ps[i].ID]
		ps[i].FolderID, ps[i].Tags, ps[i].Review = x.folder, x.tags, cmp.Or(x.review, ReviewDraft)
		ps[i].Outdated = x.outdated && !u.External
		if ps[i].Tags == nil {
			ps[i].Tags = []string{}
		}
	}
	return nil
}

func ids(ps []Page) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.ID
	}
	return out
}

func normalizeTag(t string) string {
	return strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(t), "#")))
}

func cleanTags(tags []string) ([]string, error) {
	clean := []string{}
	for _, t := range tags {
		t = normalizeTag(t)
		if t == "" || slices.Contains(clean, t) {
			continue
		}
		if utf8.RuneCountInString(t) > maxTagRunes || strings.ContainsAny(t, ",\n\r\t") {
			return nil, fmt.Errorf("%w: a tag has at most %d characters and no commas", ErrInvalid, maxTagRunes)
		}
		clean = append(clean, t)
	}
	if len(clean) > maxTags {
		return nil, fmt.Errorf("%w: at most %d tags", ErrInvalid, maxTags)
	}
	slices.Sort(clean)
	return clean, nil
}

func (s *Service) SetTags(ctx context.Context, u auth.User, id string, tags []string) ([]string, error) {
	return s.editTags(ctx, u, id, func([]string) []string { return tags })
}

// AddTag gives the page one more tag.
func (s *Service) AddTag(ctx context.Context, u auth.User, id, tag string) error {
	if normalizeTag(tag) == "" {
		return errNoTag
	}
	_, err := s.editTags(ctx, u, id, func(now []string) []string { return append(now, tag) })
	return err
}

// RemoveTag takes one tag off the page, if it has it.
func (s *Service) RemoveTag(ctx context.Context, u auth.User, id, tag string) error {
	_, err := s.editTags(ctx, u, id, func(now []string) []string {
		return slices.DeleteFunc(now, func(t string) bool { return t == normalizeTag(tag) })
	})
	return err
}

var errNoTag = fmt.Errorf("%w: hãy nhập một thẻ", ErrInvalid)

func (s *Service) editTags(ctx context.Context, u auth.User, id string, edit func(now []string) []string) ([]string, error) {
	p, err := s.authorize(ctx, u, id, RoleEdit)
	if err != nil {
		return nil, err
	}
	if p.DeletedAt != nil {
		return nil, ErrNotFound
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var list string
	if err := tx.QueryRowContext(ctx, `SELECT json_group_array(tag) FROM page_tags WHERE page_id = ?`, id).Scan(&list); err != nil {
		return nil, err
	}
	var now []string
	if err := json.Unmarshal([]byte(list), &now); err != nil {
		return nil, err
	}
	clean, err := cleanTags(edit(now))
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_tags WHERE page_id = ?`, id); err != nil {
		return nil, err
	}
	for _, t := range clean {
		if _, err := tx.ExecContext(ctx, `INSERT INTO page_tags(page_id, tag) VALUES (?, ?)`, id, t); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.indexChanged(id)
	return clean, nil
}

const visibleFrom = `FROM pages p
	WHERE p.deleted_at IS NULL AND EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = p.id AND a.user_id = ?)`

type TagCount struct {
	Name  string
	Count int
}

func (s *Service) TeamTags(ctx context.Context, u auth.User) ([]TagCount, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT t.tag, count(*) FROM page_tags t
		WHERE t.page_id IN (SELECT p.id `+visibleFrom+`) GROUP BY t.tag ORDER BY t.tag`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TagCount{}
	for rows.Next() {
		var t TagCount
		if err := rows.Scan(&t.Name, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

type Person struct{ Email, Name string }

// VisibleTitles maps the pages u can open among ids to their titles.
func (s *Service) VisibleTitles(ctx context.Context, u auth.User, ids []string) (map[string]string, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.title `+visibleFrom+` AND p.id IN (SELECT value FROM json_each(?))`, u.ID, string(list))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var id, title string
		if err := rows.Scan(&id, &title); err != nil {
			return nil, err
		}
		out[id] = title
	}
	return out, rows.Err()
}

func (s *Service) Owners(ctx context.Context, u auth.User) ([]Person, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.email, u.name FROM users u
		WHERE u.id IN (SELECT p.owner_id `+visibleFrom+`) ORDER BY u.name, u.email`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		var p Person
		if err := rows.Scan(&p.Email, &p.Name); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

type Folder struct {
	ID, ParentID int64
	Name         string
	CanManage    bool
	WorkspaceID  int64
}

const MaxFoldersPerUser = 200

func validFolderName(n string) (string, error) {
	n = strings.TrimSpace(n)
	if c := utf8.RuneCountInString(n); c == 0 || c > maxFolderRunes {
		return "", fmt.Errorf("%w: folder name must be 1-%d characters", ErrInvalid, maxFolderRunes)
	}
	return n, nil
}

func (s *Service) Folders(ctx context.Context, u auth.User) ([]Folder, error) {
	if u.External {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, COALESCE(parent_id, 0), name, created_by, COALESCE(workspace_id, 0) FROM folders
		WHERE workspace_id IS NULL OR workspace_id IN (SELECT workspace_id FROM workspace_users WHERE user_id = ?)
		ORDER BY name, id`, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var top []Folder
	children := map[int64][]Folder{}
	for rows.Next() {
		var f Folder
		var by int64
		if err := rows.Scan(&f.ID, &f.ParentID, &f.Name, &by, &f.WorkspaceID); err != nil {
			return nil, err
		}
		f.CanManage = by == u.ID || u.IsAdmin
		if f.ParentID == 0 {
			top = append(top, f)
		} else {
			children[f.ParentID] = append(children[f.ParentID], f)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := []Folder{}
	for _, f := range top {
		out = append(append(out, f), children[f.ID]...)
	}
	return out, nil
}

// CreateFolder creates a folder in its parent's workspace, or a team-wide one at the top level.
func (s *Service) CreateFolder(ctx context.Context, u auth.User, name string, parentID int64) (Folder, error) {
	var ws int64
	if parentID != 0 {
		if err := s.db.QueryRowContext(ctx, `SELECT COALESCE(workspace_id, 0) FROM folders WHERE id = ?`, parentID).Scan(&ws); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return Folder{}, err
		}
	}
	return s.CreateWorkspaceFolder(ctx, u, name, parentID, ws)
}

func (s *Service) createFolder(ctx context.Context, u auth.User, name string, parentID, wsID int64) (Folder, error) {
	name, err := validFolderName(name)
	if err != nil {
		return Folder{}, err
	}
	var parent sql.NullInt64
	if parentID != 0 {
		var grand sql.NullInt64
		err := s.db.QueryRowContext(ctx, `SELECT parent_id FROM folders WHERE id = ?`, parentID).Scan(&grand)
		if errors.Is(err, sql.ErrNoRows) || grand.Valid {
			return Folder{}, fmt.Errorf("%w: the parent must be an existing top-level folder", ErrInvalid)
		}
		if err != nil {
			return Folder{}, err
		}
		parent = sql.NullInt64{Int64: parentID, Valid: true}
	}
	var mine int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM folders WHERE created_by = ?`, u.ID).Scan(&mine); err != nil {
		return Folder{}, err
	}
	if mine >= MaxFoldersPerUser {
		return Folder{}, fmt.Errorf("%w: mỗi người tạo tối đa %d thư mục", ErrInvalid, MaxFoldersPerUser)
	}
	f := Folder{ParentID: parentID, Name: name, CanManage: true, WorkspaceID: wsID}
	err = s.db.QueryRowContext(ctx, `INSERT INTO folders(name, parent_id, created_by, created_at, workspace_id) VALUES (?, ?, ?, ?, ?) RETURNING id`,
		name, parent, u.ID, s.now().Unix(), sql.NullInt64{Int64: wsID, Valid: wsID != 0}).Scan(&f.ID)
	return f, err
}

func (s *Service) manageFolder(ctx context.Context, u auth.User, id int64) error {
	var by, ws int64
	err := s.db.QueryRowContext(ctx, `SELECT created_by, COALESCE(workspace_id, 0) FROM folders WHERE id = ?`, id).Scan(&by, &ws)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if u.IsAdmin {
		return nil
	}
	if by != u.ID {
		return ErrForbidden
	}
	if ws == 0 {
		return nil
	}
	member, err := s.isWorkspaceMember(ctx, u.ID, ws)
	if err == nil && !member {
		err = ErrForbidden
	}
	return err
}

func (s *Service) RenameFolder(ctx context.Context, u auth.User, id int64, name string) error {
	name, err := validFolderName(name)
	if err != nil {
		return err
	}
	if err := s.manageFolder(ctx, u, id); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `UPDATE folders SET name = ? WHERE id = ?`, name, id)
	return err
}

func (s *Service) DeleteFolder(ctx context.Context, u auth.User, id int64) error {
	if err := s.manageFolder(ctx, u, id); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM folders WHERE id = ?`, id)
	return err
}

func (s *Service) MoveToFolder(ctx context.Context, u auth.User, id string, folderID int64) error {
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return err
	}
	var folder sql.NullInt64
	if folderID != 0 {
		var ws int64
		err := s.db.QueryRowContext(ctx, `SELECT COALESCE(workspace_id, 0) FROM folders WHERE id = ?`, folderID).Scan(&ws)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: folder %d does not exist", ErrInvalid, folderID)
		}
		if err != nil {
			return err
		}
		if ws != 0 && ws != p.WorkspaceID {
			return fmt.Errorf("%w: thư mục này thuộc một không gian làm việc khác", ErrInvalid)
		}
		folder = sql.NullInt64{Int64: folderID, Valid: true}
	}
	return s.asOwner(ctx, u, id, `UPDATE pages SET folder_id = ? WHERE id = ?`, folder, id)
}
