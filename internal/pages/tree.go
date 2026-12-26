package pages

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"slices"
	"strings"

	"teampages/internal/auth"
)

const maxTreeDepth = 20

// ErrAudience marks a tree change that would give someone new or higher access and was not confirmed.
var ErrAudience = errors.New("audience grows")

// AudienceError reports how many people would gain access, or a higher role, on how many pages. Hash names exactly who
// gains what; repeating the change with it as confirm accepts that audience and no other.
type AudienceError struct {
	Users, Pages int
	Hash         string
	gains        map[grantKey]int
}

func (e *AudienceError) audit(details map[string]any) map[string]any {
	if e == nil {
		return details
	}
	if details == nil {
		details = map[string]any{}
	}
	details["added_users"], details["added_pages"] = e.Users, e.Pages
	return details
}

func (e *AudienceError) Error() string {
	return fmt.Sprintf("thay đổi này mở thêm quyền cho %d người trên %d trang", e.Users, e.Pages)
}

func (e *AudienceError) Is(target error) bool { return target == ErrAudience }

// Crumb is one ancestor in a breadcrumb; Hidden stands for ancestors the viewer cannot see.
type Crumb struct {
	ID, Title string
	Hidden    bool
}

const subtreeCTE = `WITH RECURSIVE sub(id, depth) AS (SELECT ?, 0
	UNION ALL SELECT p.id, sub.depth + 1 FROM pages p JOIN sub ON p.parent_id = sub.id WHERE sub.depth < 20) `

const inheritingCTE = `WITH RECURSIVE sub(id, depth) AS (SELECT ?, 0
	UNION ALL SELECT p.id, sub.depth + 1 FROM pages p JOIN sub ON p.parent_id = sub.id
		WHERE p.inherit_access = 1 AND sub.depth < 20) `

type grantKey struct {
	page string
	user int64
}

const pageAudience = `SELECT page_id, user_id, max(rank) FROM page_access WHERE page_id IN (SELECT value FROM json_each(?)) GROUP BY page_id, user_id`

func audience(ctx context.Context, tx *sql.Tx, byPage *sql.Stmt, roots ...string) (map[grantKey]int, error) {
	list, err := json.Marshal(roots)
	if err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `WITH RECURSIVE sub(id, depth) AS (SELECT value, 0 FROM json_each(?)
		UNION SELECT p.id, sub.depth + 1 FROM pages p JOIN sub ON p.parent_id = sub.id WHERE sub.depth < 20)
		SELECT DISTINCT sub.id FROM sub JOIN pages p ON p.id = sub.id WHERE p.deleted_at IS NULL OR sub.depth = 0`, string(list))
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var pid string
		if err := rows.Scan(&pid); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, pid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return grantsOn(ctx, tx.StmtContext(ctx, byPage), ids)
}

func grantsOn(ctx context.Context, byPage *sql.Stmt, ids []string) (map[grantKey]int, error) {
	list, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	grants, err := byPage.QueryContext(ctx, string(list))
	if err != nil {
		return nil, err
	}
	defer grants.Close()
	out := map[grantKey]int{}
	for grants.Next() {
		var k grantKey
		var rank int
		if err := grants.Scan(&k.page, &k.user, &rank); err != nil {
			return nil, err
		}
		out[k] = rank
	}
	return out, grants.Err()
}

func growth(before, after map[grantKey]int) *AudienceError {
	gains := map[grantKey]int{}
	for k, r := range after {
		if r > before[k] {
			gains[k] = r
		}
	}
	return audienceOf(gains)
}

func audienceOf(gains map[grantKey]int) *AudienceError {
	if len(gains) == 0 {
		return nil
	}
	users, pages := map[int64]bool{}, map[string]bool{}
	var lines []string
	for k, r := range gains {
		users[k.user], pages[k.page] = true, true
		lines = append(lines, fmt.Sprintf("%s|%d|%d", k.page, k.user, r))
	}
	slices.Sort(lines)
	sum := sha256.Sum256([]byte(strings.Join(lines, "\n")))
	return &AudienceError{Users: len(users), Pages: len(pages), Hash: hex.EncodeToString(sum[:8]), gains: gains}
}

func confirmedBy(confirm string) func(*AudienceError) error {
	return func(g *AudienceError) error {
		if g != nil && confirm != g.Hash {
			return g
		}
		return nil
	}
}

type audienceStep struct {
	id               string
	baseline, change func(*sql.Tx) error
}

func (a audienceStep) start(ctx context.Context, tx *sql.Tx, ownerID int64) error {
	if err := StillOwner(ctx, tx, a.id, ownerID); err != nil || a.baseline == nil {
		return err
	}
	return a.baseline(tx)
}

func (a audienceStep) run(ctx context.Context, tx *sql.Tx, byPage *sql.Stmt, ownerID int64) (before, after map[grantKey]int, err error) {
	if err := a.start(ctx, tx, ownerID); err != nil {
		return nil, nil, err
	}
	if before, err = audience(ctx, tx, byPage, a.id); err != nil {
		return nil, nil, err
	}
	if err := a.change(tx); err != nil {
		return nil, nil, err
	}
	after, err = audience(ctx, tx, byPage, a.id)
	return before, after, err
}

// changeAudience commits change unless accept, told what it would open (nil: nothing), returns an error; a nil accept
// takes any change.
func (s *Service) changeAudience(ctx context.Context, u auth.User, id string, accept func(*AudienceError) error, baseline, change func(*sql.Tx) error) (*AudienceError, error) {
	byPage, err := s.prepared(ctx, pageAudience)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	before, after, err := audienceStep{id, baseline, change}.run(ctx, tx, byPage, u.ID)
	if err != nil {
		return nil, err
	}
	g := growth(before, after)
	if accept != nil {
		if err := accept(g); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.accessChanged(id)
	s.subpagesOpened(ctx, u, id, before, after)
	return g, nil
}

// OnSubpageOpened registers fn to run for each page that inherits from parentID and gained readers through a change by
// actor, when someone else owns it.
func (s *Service) OnSubpageOpened(fn func(pageID, parentID string, ownerID int64, actor auth.User)) {
	s.onSubpageOpened = fn
}

func (s *Service) subpagesOpened(ctx context.Context, actor auth.User, id string, before, after map[grantKey]int) {
	batch := batchIn(ctx)
	if s.onSubpageOpened == nil && batch == nil {
		return
	}
	opened := map[string]bool{}
	for k, r := range after {
		if k.page != id && r > before[k] {
			opened[k.page] = true
		}
	}
	for _, page := range slices.Sorted(maps.Keys(opened)) {
		owner, _, err := s.OwnerVersion(ctx, page)
		if err != nil {
			log.Printf("opened subpage %s: %v", page, err)
			continue
		}
		if owner == actor.ID {
			continue
		}
		if batch == nil {
			s.onSubpageOpened(page, id, owner, actor)
		} else if !slices.Contains(batch.Opened[owner], page) {
			batch.Opened[owner] = append(batch.Opened[owner], page)
		}
	}
}

// SetParent places a page the user owns under parentID ("" for the top level) at index among its siblings
// (-1 for last). A change that widens who can open the page or its inheriting subpages needs confirm, the hash from the
// *AudienceError it first fails with.
func (s *Service) SetParent(ctx context.Context, u auth.User, id, parentID string, index int, confirm string) error {
	if u.External {
		return ErrForbidden
	}
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return err
	}
	if p.DeletedAt != nil {
		return errTrashedMove
	}
	if parentID == id {
		return fmt.Errorf("%w: trang không thể là trang cha của chính nó", ErrInvalid)
	}
	if parentID != "" {
		par, err := s.authorize(ctx, u, parentID, RoleEdit)
		if err != nil {
			return err
		}
		if par.DeletedAt != nil {
			return fmt.Errorf("%w: trang cha đang trong thùng rác", ErrInvalid)
		}
		if par.WorkspaceID != p.WorkspaceID {
			return fmt.Errorf("%w: trang con phải cùng không gian làm việc với trang cha", ErrInvalid)
		}
	}
	g, err := s.changeAudience(ctx, u, id, confirmedBy(confirm), nil, func(tx *sql.Tx) error {
		if parentID == "" {
			_, err := tx.ExecContext(ctx, `UPDATE pages SET parent_id = NULL, position = 0 WHERE id = ?`, id)
			return err
		}
		if err := checkPlacement(ctx, tx, id, parentID); err != nil {
			return err
		}
		return placeAmongSiblings(ctx, tx, id, parentID, index)
	})
	if err != nil {
		return err
	}
	s.audit(ctx, u.ID, "tree_move", id, g.audit(map[string]any{"from": p.ParentID, "to": parentID}))
	return nil
}

var errTrashedMove = fmt.Errorf("%w: hãy khôi phục trang từ thùng rác trước", ErrInvalid)

func checkPlacement(ctx context.Context, tx *sql.Tx, id, parentID string) error {
	var depth int
	var cycle bool
	if err := tx.QueryRowContext(ctx, `WITH RECURSIVE up(id, depth) AS (SELECT ?, 1
		UNION ALL SELECT p.parent_id, up.depth + 1 FROM pages p JOIN up ON p.id = up.id
			WHERE p.parent_id IS NOT NULL AND up.depth <= ?)
		SELECT max(depth), COALESCE(max(id = ?), 0) FROM up`, parentID, maxTreeDepth, id).Scan(&depth, &cycle); err != nil {
		return err
	}
	if cycle {
		return fmt.Errorf("%w: không thể đặt trang vào trong trang con của nó", ErrInvalid)
	}
	var height int
	if err := tx.QueryRowContext(ctx, subtreeCTE+`SELECT max(depth) FROM sub`, id).Scan(&height); err != nil {
		return err
	}
	if depth+1+height > maxTreeDepth {
		return fmt.Errorf("%w: cây trang sâu tối đa %d cấp", ErrInvalid, maxTreeDepth)
	}
	return nil
}

func placeAmongSiblings(ctx context.Context, tx *sql.Tx, id, parentID string, index int) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM pages WHERE parent_id = ? AND id <> ? ORDER BY position, title, id`, parentID, id)
	if err != nil {
		return err
	}
	var order []string
	for rows.Next() {
		var sib string
		if err := rows.Scan(&sib); err != nil {
			rows.Close()
			return err
		}
		order = append(order, sib)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if index < 0 || index > len(order) {
		index = len(order)
	}
	order = slices.Insert(order, index, id)
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET parent_id = ? WHERE id = ?`, parentID, id); err != nil {
		return err
	}
	for i, pid := range order {
		if _, err := tx.ExecContext(ctx, `UPDATE pages SET position = ? WHERE id = ?`, i, pid); err != nil {
			return err
		}
	}
	return nil
}

// SetInherit turns "Kế thừa quyền từ trang cha" on or off for a page the user owns; turning it on needs confirm
// when it widens the audience.
func (s *Service) SetInherit(ctx context.Context, u auth.User, id string, on bool, confirm string) error {
	if u.External {
		return ErrForbidden
	}
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil {
		return err
	}
	if p.DeletedAt != nil {
		return errTrashedMove
	}
	g, err := s.changeAudience(ctx, u, id, confirmedBy(confirm), nil, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE pages SET inherit_access = ? WHERE id = ?`, on, id)
		return err
	})
	if err != nil {
		return err
	}
	s.audit(ctx, u.ID, "tree_inherit", id, g.audit(map[string]any{"on": on}))
	return nil
}

// Breadcrumb lists the page's ancestors from the top; ancestors above the first one the user cannot view
// collapse into one Hidden crumb.
func (s *Service) Breadcrumb(ctx context.Context, u auth.User, id string) ([]Crumb, error) {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return nil, err
	}
	var out []Crumb
	for parent := p.ParentID; parent != "" && len(out) < maxTreeDepth; {
		a, err := s.authorize(ctx, u, parent, RoleView)
		if errors.Is(err, ErrNotFound) || (err == nil && a.DeletedAt != nil) {
			out = append(out, Crumb{Hidden: true})
			break
		}
		if err != nil {
			return nil, err
		}
		out = append(out, Crumb{ID: a.ID, Title: a.Title})
		parent = a.ParentID
	}
	slices.Reverse(out)
	return out, nil
}

func (s *Service) inheritingDescendants(id string) ([]string, error) {
	return s.pageIDs(context.Background(), inheritingCTE+`SELECT id FROM sub WHERE depth > 0`, id)
}

func (s *Service) detachedBy(ctx context.Context, id string) ([]string, error) {
	children, err := s.pageIDs(ctx, `SELECT id FROM pages WHERE parent_id = ?`, id)
	if err != nil {
		return nil, err
	}
	var affected []string
	for _, c := range children {
		more, err := s.inheritingDescendants(c)
		if err != nil {
			return nil, err
		}
		affected = append(append(affected, c), more...)
	}
	return affected, nil
}

// TreeNode is a page in depth-first order; a page whose parent the viewer cannot open sits at the top.
type TreeNode struct {
	Page        Page
	Depth       int
	HasChildren bool
}

// PageTree lists the pages the user can open as a tree, optionally within a workspace or below root.
func (s *Service) PageTree(ctx context.Context, u auth.User, workspace int64, root string) ([]TreeNode, error) {
	if root != "" {
		if _, err := s.authorize(ctx, u, root, RoleView); err != nil {
			return nil, err
		}
	}
	ps, err := s.List(ctx, u, ListFilter{Tab: TabAll, Workspace: workspace})
	if err != nil {
		return nil, err
	}
	return buildTree(ps, root), nil
}

func buildTree(ps []Page, root string) []TreeNode {
	visible := map[string]bool{}
	for _, p := range ps {
		visible[p.ID] = true
	}
	kids := map[string][]Page{}
	for _, p := range ps {
		if !visible[p.ParentID] {
			p.ParentID = ""
		}
		kids[p.ParentID] = append(kids[p.ParentID], p)
	}
	for _, k := range kids {
		slices.SortFunc(k, func(a, b Page) int {
			return cmp.Or(cmp.Compare(a.Position, b.Position), strings.Compare(a.Title, b.Title), strings.Compare(a.ID, b.ID))
		})
	}
	var out []TreeNode
	var walk func(parent string, depth int)
	walk = func(parent string, depth int) {
		if depth >= maxTreeDepth {
			return
		}
		for _, p := range kids[parent] {
			out = append(out, TreeNode{Page: p, Depth: depth, HasChildren: len(kids[p.ID]) > 0})
			walk(p.ID, depth+1)
		}
	}
	walk(root, 0)
	return out
}
