package templates

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	teamPrefix       = "team-"
	maxTeamName      = 100
	maxTeamDesc      = 300
	maxTeamPerAuthor = 50
)

// TeamTemplate is a page a member saved for the team or one workspace to start new pages from.
type TeamTemplate struct {
	Name         string    `json:"name"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
	Kind         string    `json:"kind"`
	WorkspaceID  int64     `json:"workspace_id,omitempty"`
	Workspace    string    `json:"workspace,omitempty"`
	Author       string    `json:"author"`
	Placeholders []string  `json:"placeholders"`
	CanDelete    bool      `json:"can_delete"`
	CreatedAt    time.Time `json:"created_at"`
	ID           int64     `json:"-"`
	authorID     int64
}

type teamFile struct {
	Path string `json:"path"`
	Data []byte `json:"data"`
}

type teamContent struct {
	Files   []teamFile    `json:"files"`
	Records []live.Record `json:"records,omitempty"`
}

// Team stores team templates; templates never hold private collections (comments, votes) or page history.
type Team struct {
	db    *sql.DB
	pages *pages.Service
	live  *live.Server
	now   func() time.Time
}

func NewTeam(db *sql.DB, ps *pages.Service, ls *live.Server, now func() time.Time) *Team {
	return &Team{db: db, pages: ps, live: ls, now: now}
}

// TeamID parses a team template name such as "team-12".
func TeamID(name string) (int64, bool) {
	rest, ok := strings.CutPrefix(name, teamPrefix)
	if !ok {
		return 0, false
	}
	id, err := strconv.ParseInt(rest, 10, 64)
	return id, err == nil && id > 0
}

func cleanText(s string, max int, what string, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if required && s == "" {
		return "", fmt.Errorf("%w: thiếu %s", pages.ErrInvalid, what)
	}
	if utf8.RuneCountInString(s) > max {
		return "", fmt.Errorf("%w: %s tối đa %d ký tự", pages.ErrInvalid, what, max)
	}
	return s, nil
}

// Save copies a page's current version (plain) or live snapshot (live) into a new team template.
func (t *Team) Save(ctx context.Context, u auth.User, pageID, name, desc string, workspaceID int64) (TeamTemplate, error) {
	name, err := cleanText(name, maxTeamName, "tên mẫu", true)
	if err != nil {
		return TeamTemplate{}, err
	}
	if desc, err = cleanText(desc, maxTeamDesc, "mô tả", false); err != nil {
		return TeamTemplate{}, err
	}
	p, err := t.pages.Get(ctx, u, pageID)
	if err != nil {
		return TeamTemplate{}, err
	}
	if p.MyRole < pages.RoleEdit || p.DeletedAt != nil {
		return TeamTemplate{}, pages.ErrForbidden
	}
	if !u.IsAdmin && (p.WorkspaceID != 0 && workspaceID != p.WorkspaceID || workspaceID == 0 && p.MyRole < pages.RoleOwner) {
		return TeamTemplate{}, pages.ErrForbidden
	}
	if workspaceID != 0 {
		in, err := t.pages.InWorkspace(ctx, u, workspaceID)
		if err != nil {
			return TeamTemplate{}, err
		}
		if !in {
			return TeamTemplate{}, pages.ErrForbidden
		}
	}
	var n int
	if err := t.db.QueryRowContext(ctx, `SELECT count(*) FROM team_templates WHERE author_id = ?`, u.ID).Scan(&n); err != nil {
		return TeamTemplate{}, err
	}
	if n >= maxTeamPerAuthor {
		return TeamTemplate{}, fmt.Errorf("%w: mỗi người lưu tối đa %d mẫu", pages.ErrInvalid, maxTeamPerAuthor)
	}
	c, kind, err := t.snapshot(ctx, u, p)
	if err != nil {
		return TeamTemplate{}, err
	}
	names := contentPlaceholders(c, kind)
	blob, err := json.Marshal(c)
	if err != nil {
		return TeamTemplate{}, err
	}
	if limit := t.pages.Limits().MaxVersionBytes; limit > 0 && int64(len(blob)) > 2*limit {
		return TeamTemplate{}, fmt.Errorf("%w: trang quá lớn để lưu làm mẫu", pages.ErrInvalid)
	}
	ph, _ := json.Marshal(names)
	var ws sql.NullInt64
	if workspaceID != 0 {
		ws = sql.NullInt64{Int64: workspaceID, Valid: true}
	}
	var id int64
	err = t.db.QueryRowContext(ctx, `INSERT INTO team_templates(name, description, kind, workspace_id, author_id, placeholders, content, bytes, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, name, desc, kind, ws, u.ID, string(ph), blob, len(blob), t.now().Unix()).Scan(&id)
	if err != nil {
		return TeamTemplate{}, err
	}
	return t.Get(ctx, u, id)
}

func (t *Team) snapshot(ctx context.Context, u auth.User, p pages.Page) (teamContent, string, error) {
	files, err := t.pages.ReadFiles(ctx, u, p.ID, 0)
	if err != nil {
		return teamContent{}, "", err
	}
	var c teamContent
	var seedFile string
	if p.LiveKind != "" {
		k, recs, err := t.live.TemplateRecords(ctx, u.ID, p.ID)
		if err != nil {
			return teamContent{}, "", err
		}
		if recs, err = unbound(k.Name, recs); err != nil {
			return teamContent{}, "", err
		}
		seedFile, c.Records = k.SeedFile, recs
	}
	for _, f := range files {
		if f.Path != seedFile {
			c.Files = append(c.Files, teamFile{f.Path, f.Data})
		}
	}
	return c, p.LiveKind, nil
}

func contentPlaceholders(c teamContent, kind string) []string {
	var texts []string
	for _, f := range c.Files {
		if kind == "" && isHTML(f.Path) {
			texts = append(texts, htmlTextRuns(string(f.Data))...)
		}
	}
	for _, r := range c.Records {
		if _, err := jsonStrings(r.Data, func(s string) string {
			texts = append(texts, s)
			return s
		}); err != nil {
			log.Printf("team template: record %s/%s: %v", r.Coll, r.ID, err)
		}
	}
	return placeholders(texts...)
}

const teamCols = `t.id, t.name, t.description, t.kind, COALESCE(t.workspace_id, 0), COALESCE(w.name, ''), COALESCE(t.author_id, 0), COALESCE(us.name, us.email, ''), t.placeholders, t.created_at`

const teamFrom = ` FROM team_templates t LEFT JOIN workspaces w ON w.id = t.workspace_id LEFT JOIN users us ON us.id = t.author_id
	WHERE (t.workspace_id IS NULL OR ? OR t.workspace_id IN (SELECT workspace_id FROM workspace_users WHERE user_id = ?))`

func scanTeam(row interface{ Scan(...any) error }, u auth.User) (TeamTemplate, error) {
	var tt TeamTemplate
	var ph string
	var at int64
	if err := row.Scan(&tt.ID, &tt.Title, &tt.Description, &tt.Kind, &tt.WorkspaceID, &tt.Workspace, &tt.authorID, &tt.Author, &ph, &at); err != nil {
		return TeamTemplate{}, err
	}
	tt.Name = teamPrefix + strconv.FormatInt(tt.ID, 10)
	tt.CreatedAt = time.Unix(at, 0).UTC()
	tt.CanDelete = u.IsAdmin || (tt.authorID != 0 && tt.authorID == u.ID)
	if json.Unmarshal([]byte(ph), &tt.Placeholders) != nil || tt.Placeholders == nil {
		tt.Placeholders = []string{}
	}
	return tt, nil
}

// List returns the team templates u may use: team-wide ones and those of workspaces u belongs to (all for the admin), newest first.
func (t *Team) List(ctx context.Context, u auth.User) ([]TeamTemplate, error) {
	rows, err := t.db.QueryContext(ctx, `SELECT `+teamCols+teamFrom+` ORDER BY t.created_at DESC, t.id DESC`, u.IsAdmin, u.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TeamTemplate{}
	for rows.Next() {
		tt, err := scanTeam(rows, u)
		if err != nil {
			return nil, err
		}
		out = append(out, tt)
	}
	return out, rows.Err()
}

// Get returns one team template u may use, else pages.ErrNotFound.
func (t *Team) Get(ctx context.Context, u auth.User, id int64) (TeamTemplate, error) {
	tt, err := scanTeam(t.db.QueryRowContext(ctx, `SELECT `+teamCols+teamFrom+` AND t.id = ?`, u.IsAdmin, u.ID, id), u)
	if errors.Is(err, sql.ErrNoRows) {
		return TeamTemplate{}, pages.ErrNotFound
	}
	return tt, err
}

// Delete removes a team template; only its author or the admin may.
func (t *Team) Delete(ctx context.Context, u auth.User, id int64) error {
	tt, err := t.Get(ctx, u, id)
	if err != nil {
		return err
	}
	if !tt.CanDelete {
		return pages.ErrForbidden
	}
	_, err = t.db.ExecContext(ctx, `DELETE FROM team_templates WHERE id = ?`, id)
	return err
}

// Create makes a new page owned by u from the named team template, replacing {{name}} placeholders in text with values.
func (t *Team) Create(ctx context.Context, u auth.User, name, title string, values map[string]string) (pages.Page, error) {
	id, ok := TeamID(name)
	if !ok {
		return pages.Page{}, fmt.Errorf("%w: không có mẫu %q", pages.ErrInvalid, name)
	}
	tt, err := t.Get(ctx, u, id)
	if err != nil {
		return pages.Page{}, err
	}
	if err := checkValues(values); err != nil {
		return pages.Page{}, err
	}
	var blob []byte
	if err := t.db.QueryRowContext(ctx, `SELECT content FROM team_templates WHERE id = ?`, id).Scan(&blob); err != nil {
		return pages.Page{}, err
	}
	var c teamContent
	if err := json.Unmarshal(blob, &c); err != nil {
		return pages.Page{}, err
	}
	files := make([]pages.File, len(c.Files))
	for i, f := range c.Files {
		data := f.Data
		if tt.Kind == "" && isHTML(f.Path) {
			data = []byte(fillHTML(string(data), values))
		}
		files[i] = pages.File{Path: f.Path, Data: data}
	}
	if k, ok := t.live.Kind(tt.Kind); ok {
		if c.Records, err = k.ShownOf(c.Records); err != nil {
			return pages.Page{}, err
		}
	}
	recs, err := fillRecords(c.Records, values)
	if err != nil {
		return pages.Page{}, err
	}
	p, err := t.pages.Create(ctx, u, cmp.Or(strings.TrimSpace(title), tt.Title), files)
	if err != nil || tt.Kind == "" {
		return p, err
	}
	if _, err := t.live.Fill(ctx, u.ID, p.ID, recs); err != nil {
		if derr := t.pages.Delete(ctx, u, p.ID); derr != nil {
			log.Printf("team template %d: trash half-made page %s: %v", id, p.ID, derr)
		}
		return pages.Page{}, err
	}
	return p, nil
}

func checkValues(values map[string]string) error {
	if len(values) > maxPlaceholders {
		return fmt.Errorf("%w: tối đa %d chỗ điền", pages.ErrInvalid, maxPlaceholders)
	}
	for k, v := range values {
		if utf8.RuneCountInString(v) > maxValueRunes || utf8.RuneCountInString(k) > 40 {
			return fmt.Errorf("%w: giá trị điền tối đa %d ký tự", pages.ErrInvalid, maxValueRunes)
		}
	}
	return nil
}

func fillRecords(recs []live.Record, values map[string]string) ([]live.Record, error) {
	out := make([]live.Record, len(recs))
	for i, r := range recs {
		out[i] = r
		if len(values) == 0 {
			continue
		}
		data, err := jsonStrings(r.Data, func(s string) string { return fillText(s, values, func(v string) string { return v }) })
		if err != nil {
			return nil, err
		}
		out[i].Data = data
	}
	return out, nil
}
