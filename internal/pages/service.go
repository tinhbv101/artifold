// Package pages holds pages, their versions on disk, roles, sharing and trash.
package pages

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"

	"teampages/internal/auth"
	"teampages/internal/ratelimit"
	"teampages/internal/search"
)

const maxTitleRunes = 200

var (
	ErrNotFound  = errors.New("not found")
	ErrForbidden = errors.New("forbidden")
	ErrInvalid   = errors.New("invalid input")
)

// ConflictError means base_version is stale; Current is the page's current version.
type ConflictError struct{ Current int }

func (e *ConflictError) Error() string {
	return fmt.Sprintf("version conflict: current version is %d", e.Current)
}

type Page struct {
	ID, Title, OwnerEmail string
	OwnerName             string
	OwnerID               int64
	TeamAccess            Role
	CurrentVersion        int
	CreatedAt, UpdatedAt  time.Time
	DeletedAt             *time.Time
	MyRole                Role
	ViewOnly              bool
	Pinned                bool // by the viewing user
	Public                bool // a public link is on
	Shared                bool // shared with at least one email
	LiveKind              string
	Tags                  []string
	FolderID              int64
	WorkspaceID           int64
	ParentID              string
	Position              int
	InheritAccess         bool
	Review                string
	Outdated              bool // its review day has come; never set for a guest
	LockedAt              *time.Time
	LockedByID            int64
	LockedBy              string
	EditorsLock           bool
	CanLock, CanUnlock    bool // by the viewing user
	// Set only in search results: plain snippet text and the first match's [start, end) byte offsets in it.
	Snippet      string
	SnippetMatch []int
}

type Tab string

const (
	TabMine   Tab = "mine"
	TabShared Tab = "shared"
	TabTeam   Tab = "team"
	TabTrash  Tab = "trash"
	TabAll    Tab = "all"
)

type ListFilter struct {
	Tab       Tab
	Query     string
	Kind      string
	Owner     string
	Tag       string
	Folder    int64
	Workspace int64
	From, To  time.Time
	Review    string
	Parent    string
	Outdated  bool
	Locked    bool
}

type Service struct {
	db      *sql.DB
	users   *auth.Store
	dataDir string
	lim     Limits
	markers map[string]string // live kind name -> runtime marker
	seeds   map[string]string // runtime marker -> seed file
	now     func() time.Time
	// onAccess is set once at startup, before serving.
	onAccess      func(pageID string)
	onVersion     func(pageID string, version int, ownerID int64)
	onLiveVersion func(ctx context.Context, pageID string)
	onIndex       func(pageID string)
	onComment     func(pageID string, actor auth.User, c Comment)
	onShare       func(pageID string, actor auth.User, email string)
	onAudit       func(ctx context.Context, actorID int64, action, pageID string, details map[string]any)
	index         *search.Index

	onGuestComment func(pageID string, c Comment)
	onReview       func(ReviewEvent)
	onRetention    func(pageID string, ownerID int64, trashAt time.Time)

	onSubpageOpened func(pageID, parentID string, ownerID int64, actor auth.User)
	onBatch         func(Batch)

	live       LiveStore
	onHandover func(HandoverEvent)

	onAccessRequest func(r AccessRequest, ownerID int64) error
	onRead          func(ReadEvent) error
	onReviewDay     func(pageID string, userID int64) error
	onLock          func(p Page, locked bool)
	lockTurns       *ratelimit.Limiter
	copyTurns       *ratelimit.Limiter
	copySlot        chan struct{}
	copyWait        time.Duration

	onAttachmentComment func(pageID string, actor auth.User, c AttachmentComment, participants []int64)
	onAttachmentAdded   func()

	stmtsMu sync.Mutex
	stmts   map[string]*sql.Stmt

	hostsMu     sync.Mutex
	mappedSlugs map[string]int64
	mappedHosts map[string]int64
}

func NewService(db *sql.DB, users *auth.Store, dataDir string, lim Limits, markers map[string]string, now func() time.Time) *Service {
	return &Service{db: db, users: users, dataDir: dataDir, lim: lim, markers: markers, now: now, index: search.New(db), lockTurns: ratelimit.New(lockTurnsPerMinute, time.Minute, now),
		copyTurns: ratelimit.New(copiesPerMinute, time.Minute, now), copySlot: make(chan struct{}, 1), copyWait: copyWait}
}

func (s *Service) Limits() Limits { return s.lim }

// SetSeeds names the seed file of each runtime marker, which only editors may read; set it once at startup, before serving.
func (s *Service) SetSeeds(byMarker map[string]string) { s.seeds = byMarker }

// OnAccessChange registers fn to run after a committed change that may alter who can read a page or what it is.
func (s *Service) OnAccessChange(fn func(pageID string)) { s.onAccess = fn }

// OnNewVersion registers fn to run after a committed new version of a plain (non-live) page.
func (s *Service) OnNewVersion(fn func(pageID string, version int, ownerID int64)) { s.onVersion = fn }

// OnNewLiveVersion registers fn to run after a committed new version of a live page; its context tells whether the page is a copy (Copying).
func (s *Service) OnNewLiveVersion(fn func(ctx context.Context, pageID string)) { s.onLiveVersion = fn }

// OnComment registers fn to run after a page comment is stored.
func (s *Service) OnComment(fn func(pageID string, actor auth.User, c Comment)) { s.onComment = fn }

// OnShare registers fn to run after an email newly gets access; role changes do not fire it.
func (s *Service) OnShare(fn func(pageID string, actor auth.User, email string)) { s.onShare = fn }

func (s *Service) versionAdded(ctx context.Context, id string, version int, ownerID int64, liveKind string) {
	if s.onVersion != nil && liveKind == "" {
		s.onVersion(id, version, ownerID)
	}
	if s.onLiveVersion != nil && liveKind != "" {
		s.onLiveVersion(ctx, id)
	}
}

func (s *Service) accessChanged(id string) {
	if s.onAccess == nil {
		return
	}
	s.onAccess(id)
	below, err := s.inheritingDescendants(id)
	if err != nil {
		log.Printf("inheriting subpages of %s: %v", id, err)
	}
	for _, d := range below {
		s.onAccess(d)
	}
}

// pageSelect binds the viewer's ID twice: for page_access, the one place roles are decided, and for the pin.
const pageSelect = `SELECT p.id, p.title, u.email, u.name, p.owner_id, p.team_access, p.current_version,
	p.created_at, p.updated_at, p.deleted_at, acc.share_rank, acc.team_rank, pin.user_id IS NOT NULL,
	EXISTS (SELECT 1 FROM page_links l WHERE l.page_id = p.id),
	EXISTS (SELECT 1 FROM page_shares sh WHERE sh.page_id = p.id) OR EXISTS (SELECT 1 FROM page_group_shares gs WHERE gs.page_id = p.id),
	p.live_kind, COALESCE(p.workspace_id, 0), COALESCE(acc.view_only, 0), COALESCE(p.parent_id, ''), p.position, p.inherit_access,
	p.locked_at, COALESCE(p.locked_by, 0), COALESCE(lk.name, ''), COALESCE(lk.email, ''), p.editors_lock
	FROM pages p JOIN users u ON u.id = p.owner_id
	LEFT JOIN users lk ON lk.id = p.locked_by
	LEFT JOIN (SELECT page_id, max(rank) AS rank, max(CASE WHEN via IN ('share', 'guest', 'guest_view') THEN rank END) AS share_rank,
		max(CASE via WHEN 'team' THEN rank END) AS team_rank, min(via = 'guest_view') AS view_only
		FROM page_access WHERE user_id = ? GROUP BY page_id) acc ON acc.page_id = p.id
	LEFT JOIN page_pins pin ON pin.page_id = p.id AND pin.user_id = ? `

// onePageSelect is pageSelect narrowed to one page inside page_access, so a single check never builds the viewer's
// access over every page; it binds the viewer, the page, the viewer and the page.
var onePageSelect = strings.Replace(pageSelect, "FROM page_access WHERE user_id = ? GROUP BY", "FROM page_access WHERE user_id = ? AND page_id = ? GROUP BY", 1) + `WHERE p.id = ?`

func scanPage(row interface{ Scan(...any) error }, u auth.User) (Page, error) {
	var p Page
	var team sql.NullString
	var shareRank, teamRank sql.NullInt64
	var created, updated int64
	var deleted, locked sql.NullInt64
	var lockerEmail string
	if err := row.Scan(&p.ID, &p.Title, &p.OwnerEmail, &p.OwnerName, &p.OwnerID, &team, &p.CurrentVersion,
		&created, &updated, &deleted, &shareRank, &teamRank, &p.Pinned, &p.Public, &p.Shared, &p.LiveKind, &p.WorkspaceID, &p.ViewOnly,
		&p.ParentID, &p.Position, &p.InheritAccess, &locked, &p.LockedByID, &p.LockedBy, &lockerEmail, &p.EditorsLock); err != nil {
		return Page{}, err
	}
	p.CreatedAt, p.UpdatedAt = time.Unix(created, 0).UTC(), time.Unix(updated, 0).UTC()
	p.TeamAccess = roleOrNone(team)
	owner := p.OwnerID
	if u.External {
		owner, p.OwnerEmail = 0, ""
	}
	p.MyRole = EffectiveRole(owner, u.ID, Role(shareRank.Int64), Role(teamRank.Int64))
	p.ViewOnly = p.ViewOnly && p.MyRole == RoleView
	if deleted.Valid {
		t := time.Unix(deleted.Int64, 0).UTC()
		p.DeletedAt = &t
		if p.MyRole != RoleOwner {
			p.MyRole = RoleNone
		}
	}
	if locked.Valid {
		t := time.Unix(locked.Int64, 0).UTC()
		p.LockedAt = &t
		if !u.External {
			p.LockedBy = cmp.Or(p.LockedBy, lockerEmail)
		}
	}
	p.CanLock, p.CanUnlock = !locked.Valid && p.mayLock(u), locked.Valid && p.mayUnlock(u)
	return p, nil
}

func roleOrNone(s sql.NullString) Role {
	r, err := ParseRole(s.String)
	if err != nil {
		return RoleNone
	}
	return r
}

// prepared keeps one statement per query: page_access is large enough that planning it dominates a one-page lookup.
func (s *Service) prepared(ctx context.Context, query string) (*sql.Stmt, error) {
	s.stmtsMu.Lock()
	defer s.stmtsMu.Unlock()
	if st, ok := s.stmts[query]; ok {
		return st, nil
	}
	st, err := s.db.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	if s.stmts == nil {
		s.stmts = map[string]*sql.Stmt{}
	}
	s.stmts[query] = st
	return st, nil
}

// authorize loads the page and requires at least min; RoleNone is reported as ErrNotFound.
func (s *Service) authorize(ctx context.Context, u auth.User, id string, min Role) (Page, error) {
	one, err := s.prepared(ctx, onePageSelect)
	if err != nil {
		return Page{}, err
	}
	p, err := scanPage(one.QueryRowContext(ctx, u.ID, id, u.ID, id), u)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && p.MyRole == RoleNone) {
		return Page{}, ErrNotFound
	}
	if err != nil {
		return Page{}, err
	}
	if p.MyRole < min {
		return Page{}, ErrForbidden
	}
	return p, nil
}

func (s *Service) Get(ctx context.Context, u auth.User, id string) (Page, error) {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return Page{}, err
	}
	ps := []Page{p}
	if err := s.attachOrganize(ctx, u, ps); err != nil {
		return Page{}, err
	}
	return ps[0], nil
}

// Access is Get by user id for token holders; a de-whitelisted user or a trashed page gives ErrNotFound.
func (s *Service) Access(ctx context.Context, userID int64, pageID string) (Page, error) {
	u, err := s.admitted(ctx, userID)
	if err != nil {
		return Page{}, err
	}
	p, err := s.authorize(ctx, u, pageID, RoleView)
	if err != nil {
		return Page{}, err
	}
	if p.DeletedAt != nil {
		return Page{}, ErrNotFound
	}
	return p, nil
}

func (s *Service) admitted(ctx context.Context, userID int64) (auth.User, error) {
	u, err := s.users.UserByID(ctx, userID)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.User{}, ErrNotFound
	}
	if err != nil {
		return auth.User{}, err
	}
	// Tokens outlive whitelist removal and guest invites, so re-check them on every use.
	member, guest, err := s.users.Admit(ctx, u.Email)
	if err != nil {
		return auth.User{}, err
	}
	if !member && !guest {
		return auth.User{}, ErrNotFound
	}
	return u, nil
}

// Untrashed returns what reading the records of a page takes, without any access check; ErrNotFound when it is in the trash.
func (s *Service) Untrashed(ctx context.Context, id string) (Page, error) {
	p := Page{ID: id}
	err := s.db.QueryRowContext(ctx, `SELECT title, owner_id, live_kind, current_version FROM pages WHERE id = ? AND deleted_at IS NULL`, id).
		Scan(&p.Title, &p.OwnerID, &p.LiveKind, &p.CurrentVersion)
	if errors.Is(err, sql.ErrNoRows) {
		return Page{}, ErrNotFound
	}
	return p, err
}

// AccessRestored tells whether the user may view the page once it is out of the trash.
func (s *Service) AccessRestored(ctx context.Context, userID int64, pageID string) (bool, error) {
	_, err := s.admitted(ctx, userID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return false, err
	}
	admitted := err == nil
	may, err := s.prepared(ctx, `SELECT EXISTS (SELECT 1 FROM page_access WHERE page_id = ? AND user_id = ? AND (? OR via IN ('guest', 'guest_view')))`)
	if err != nil {
		return false, err
	}
	var ok bool
	err = may.QueryRowContext(ctx, pageID, userID, admitted).Scan(&ok)
	return ok, err
}

// Viewers lists whitelisted users and admitted guests who can view an untrashed page, as page_access decides.
func (s *Service) Viewers(ctx context.Context, pageID string) ([]auth.User, error) {
	st, err := s.prepared(ctx, `SELECT DISTINCT a.user_id FROM page_access a JOIN pages p ON p.id = a.page_id
		WHERE a.page_id = ? AND p.deleted_at IS NULL ORDER BY a.user_id`)
	if err != nil {
		return nil, err
	}
	rows, err := st.QueryContext(ctx, pageID)
	if err != nil {
		return nil, err
	}
	// Collect ids first: the single pooled connection is busy while rows are open.
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var out []auth.User
	for _, id := range ids {
		u, err := s.users.UserByID(ctx, id)
		if err != nil {
			return nil, err
		}
		member, guest, err := s.users.Admit(ctx, u.Email)
		if err != nil {
			return nil, err
		}
		if member || guest {
			out = append(out, u)
		}
	}
	return out, nil
}

// LivePageIDs lists untrashed pages whose current version is of the given live kind, for maintenance.
func (s *Service) LivePageIDs(ctx context.Context, kind string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM pages WHERE live_kind = ? AND deleted_at IS NULL ORDER BY id`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ThumbTarget is a page version that should have a thumbnail; live pages have one of their current state.
type ThumbTarget struct {
	ID       string
	Version  int
	OwnerID  int64
	LiveKind string
}

// ThumbTargets lists untrashed pages at their current version, for the thumbnail backfill.
func (s *Service) ThumbTargets(ctx context.Context) ([]ThumbTarget, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, current_version, owner_id, live_kind FROM pages
		WHERE deleted_at IS NULL ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ThumbTarget
	for rows.Next() {
		var t ThumbTarget
		if err := rows.Scan(&t.ID, &t.Version, &t.OwnerID, &t.LiveKind); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// LiveKind names the kind whose runtime marker the root index.html references, or "" for a plain page.
// Plain substring match: the spec only asks that the page references the runtime.
func LiveKind(files []File, markers map[string]string) string {
	for _, f := range files {
		if f.Path != "index.html" {
			continue
		}
		// Sorted, so a page referencing two runtimes always gets the same kind.
		for _, name := range slices.Sorted(maps.Keys(markers)) {
			if m := markers[name]; m != "" && bytes.Contains(f.Data, []byte(m)) {
				return name
			}
		}
	}
	return ""
}

func validTitle(t string) (string, error) {
	t = strings.TrimSpace(t)
	if n := utf8.RuneCountInString(t); n == 0 || n > maxTitleRunes {
		return "", fmt.Errorf("%w: title must be 1-%d characters", ErrInvalid, maxTitleRunes)
	}
	return t, nil
}

func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return formatID(b), nil
}

func formatID(b []byte) string {
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (s *Service) Create(ctx context.Context, u auth.User, title string, files []File) (Page, error) {
	if u.External {
		return Page{}, ErrForbidden
	}
	title, err := validTitle(title)
	if err != nil {
		return Page{}, err
	}
	if files, err = NormalizeUpload(files, s.lim); err != nil {
		return Page{}, err
	}
	if err := s.checkQuota(ctx, u.ID, filesBytes(files)); err != nil {
		return Page{}, err
	}
	id, err := newID()
	if err != nil {
		return Page{}, err
	}
	kind := LiveKind(files, s.markers)
	err = s.storeVersion(ctx, id, 1, files, func(tx *sql.Tx) error {
		return s.insertPage(ctx, tx, newPage{id: id, title: title, kind: kind, owner: u.ID}, files)
	})
	if err != nil {
		return Page{}, err
	}
	s.versionAdded(context.Background(), id, 1, u.ID, kind)
	s.indexChanged(id)
	s.audit(ctx, u.ID, "create", id, map[string]any{"title": title})
	return s.Get(ctx, u, id)
}

// NewVersion publishes a full new file set on top of baseVersion, optionally renaming the page. A page keeps the
// kind of its first live version or becomes a plain page; its owner may still change the kind while it has no live data.
func (s *Service) NewVersion(ctx context.Context, u auth.User, id string, baseVersion int, files []File, title *string) (Page, error) {
	p, err := s.authorize(ctx, u, id, RoleEdit)
	if err != nil {
		return Page{}, err
	}
	var newTitle sql.NullString
	if title != nil {
		t, err := validTitle(*title)
		if err != nil {
			return Page{}, err
		}
		newTitle = sql.NullString{String: t, Valid: true}
	}
	if files, err = NormalizeUpload(files, s.lim); err != nil {
		return Page{}, err
	}
	if err := s.checkQuota(ctx, p.OwnerID, filesBytes(files)); err != nil {
		return Page{}, err
	}
	version, now, kind := baseVersion+1, s.now().Unix(), LiveKind(files, s.markers)
	err = s.storeVersion(ctx, id, version, files, func(tx *sql.Tx) error {
		var cur int
		err := tx.QueryRowContext(ctx, `SELECT current_version, owner_id FROM pages WHERE id = ? AND deleted_at IS NULL`, id).Scan(&cur, &p.OwnerID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound // trashed or purged since authorize
		}
		if err != nil {
			return err
		}
		if err := CheckUnlocked(ctx, tx, id); err != nil {
			return err
		}
		if cur != baseVersion {
			return &ConflictError{Current: cur}
		}
		if err := bindKind(ctx, tx, id, kind, p.OwnerID == u.ID); err != nil {
			return err
		}
		if err := insertVersion(ctx, tx, id, version, u.ID, now, files); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE pages SET current_version = ?, updated_at = ?, title = COALESCE(?, title),
			live_kind = ? WHERE id = ?`, version, now, newTitle, kind, id)
		return err
	})
	if err != nil {
		return Page{}, err
	}
	s.accessChanged(id)
	s.versionAdded(context.Background(), id, version, p.OwnerID, kind)
	s.indexChanged(id)
	s.audit(ctx, u.ID, "publish", id, map[string]any{"version": version})
	return s.Get(ctx, u, id)
}

func bindKind(ctx context.Context, tx *sql.Tx, id, kind string, owner bool) error {
	if kind == "" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO live_stores(page_id, seq, bytes, records, kind) VALUES (?, 0, 0, 0, ?) ON CONFLICT(page_id) DO NOTHING`, id, kind); err != nil {
		return err
	}
	var bound string
	var used bool
	if err := tx.QueryRowContext(ctx, `SELECT kind, seq > 0 OR EXISTS (SELECT 1 FROM live_drafts d WHERE d.page_id = s.page_id) FROM live_stores s WHERE page_id = ?`, id).Scan(&bound, &used); err != nil {
		return err
	}
	switch {
	case bound == kind:
		return nil
	case used:
		return fmt.Errorf("%w: trang này đã có dữ liệu của một loại trang khác, hãy tạo trang mới cho loại này", ErrInvalid)
	case !owner:
		return fmt.Errorf("%w: chỉ chủ trang được đổi loại trang, hãy tạo trang mới cho loại này", ErrInvalid)
	}
	_, err := tx.ExecContext(ctx, `UPDATE live_stores SET kind = ? WHERE page_id = ?`, kind, id)
	return err
}

// insertVersion adds the version row; the primary key turns a lost race into a ConflictError.
func insertVersion(ctx context.Context, tx *sql.Tx, id string, version int, by, now int64, files []File) error {
	size := filesBytes(files)
	_, err := tx.ExecContext(ctx, `INSERT INTO page_versions(page_id, version, created_by, created_at, size_bytes)
		VALUES (?, ?, ?, ?, ?)`, id, version, by, now, size)
	var se *sqlite.Error
	if errors.As(err, &se) && se.Code() == sqlite3.SQLITE_CONSTRAINT_PRIMARYKEY {
		var cur int
		qerr := tx.QueryRowContext(ctx, `SELECT current_version FROM pages WHERE id = ?`, id).Scan(&cur)
		if errors.Is(qerr, sql.ErrNoRows) {
			return ErrNotFound
		}
		if qerr != nil {
			return qerr
		}
		return &ConflictError{Current: cur}
	}
	return err
}

// storeVersion writes files to tmp, runs dbWork in a transaction and moves the folder into place
// before commit, so a failed commit or rename leaves neither a row nor a folder behind.
func (s *Service) storeVersion(ctx context.Context, id string, version int, files []File, dbWork func(*sql.Tx) error) error {
	tmp, err := writeTree(filepath.Join(s.dataDir, "tmp"), files)
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) // no-op once renamed
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := dbWork(tx); err != nil {
		return err
	}
	final := s.versionDir(id, version)
	if err := os.MkdirAll(filepath.Dir(final), 0o755); err != nil {
		return err
	}
	// Safe: writers are serialised and no committed row points at this version yet; clears a crash leftover.
	if err := os.RemoveAll(final); err != nil {
		return err
	}
	if err := os.Rename(tmp, final); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return errors.Join(err, os.RemoveAll(final))
	}
	return nil
}

func (s *Service) versionDir(id string, version int) string {
	return filepath.Join(s.dataDir, "pages", id, strconv.Itoa(version))
}

// FileOnDisk maps a page file to its disk path; callers must pass a path that passed ValidatePath.
func (s *Service) FileOnDisk(id string, version int, path string) string {
	return filepath.Join(s.versionDir(id, version), filepath.FromSlash(path))
}

func (s *Service) Rename(ctx context.Context, u auth.User, id, title string) error {
	if _, err := s.authorize(ctx, u, id, RoleEdit); err != nil {
		return err
	}
	title, err := validTitle(title)
	if err != nil {
		return err
	}
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := CheckUnlocked(ctx, tx, id); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `UPDATE pages SET title = ?, updated_at = ? WHERE id = ? AND deleted_at IS NULL`,
		title, now, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound // trashed or purged since authorize
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.indexChanged(id)
	s.audit(ctx, u.ID, "rename", id, map[string]any{"title": title})
	return nil
}

// Delete moves the page to the trash; a second delete keeps the original time.
func (s *Service) Delete(ctx context.Context, u auth.User, id string) error {
	_, err := s.Trash(ctx, u, id)
	return err
}

// Trash is Delete that also tells whether the page was not in the trash before.
func (s *Service) Trash(ctx context.Context, u auth.User, id string) (bool, error) {
	if _, err := s.authorize(ctx, u, id, RoleOwner); err != nil {
		return false, err
	}
	moved, err := s.trash(ctx, id, u.ID, nil)
	if err == nil && moved {
		s.audit(ctx, u.ID, "delete", id, nil)
	}
	return moved, err
}

func (s *Service) trashUnlocked(ctx context.Context, id string, ownerID int64) error {
	_, err := s.trash(ctx, id, ownerID, CheckUnlocked)
	return err
}

func (s *Service) trash(ctx context.Context, id string, ownerID int64, check func(context.Context, rowQuerier, string) error) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if err := StillOwner(ctx, tx, id, ownerID); err != nil {
		return false, err
	}
	if check != nil {
		if err := check(ctx, tx, id); err != nil {
			return false, err
		}
	}
	var trashed bool
	if err := tx.QueryRowContext(ctx, `SELECT deleted_at IS NOT NULL FROM pages WHERE id = ?`, id).Scan(&trashed); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE pages SET deleted_at = COALESCE(deleted_at, ?), attachments_public = 0 WHERE id = ?`, s.now().Unix(), id); err != nil {
		return false, err
	}
	// Trashing unpublishes for good: a later restore must not revive a link already handed out.
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_links WHERE page_id = ?`, id); err != nil {
		return false, err
	}
	// Pins go too: the trash tab has no pin control to undo them.
	if _, err := tx.ExecContext(ctx, `DELETE FROM page_pins WHERE page_id = ?`, id); err != nil {
		return false, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM retention_warnings WHERE page_id = ?`, id); err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, err
	}
	s.accessChanged(id)
	return !trashed, nil
}

// Restore brings a page back from the trash. The people it was shared with directly get it back without asking; access
// that comes back through inheritance, on the page or its subpages, needs confirm as in SetParent.
func (s *Service) Restore(ctx context.Context, u auth.User, id, confirm string) error {
	return s.RestoreIf(ctx, u, id, confirmedBy(confirm))
}

// RestoreIf is Restore with the caller's own question: accept gets the access that would come back, nil for none, and
// its error stops the restore.
func (s *Service) RestoreIf(ctx context.Context, u auth.User, id string, accept func(*AudienceError) error) error {
	p, err := s.authorize(ctx, u, id, RoleOwner)
	if err != nil || p.DeletedAt == nil {
		return err
	}
	step := restoreStep(ctx, p)
	g, err := s.changeAudience(ctx, u, id, accept, step.baseline, func(tx *sql.Tx) error {
		if err := step.change(tx); err != nil {
			return err
		}
		err := checkQuotaIn(ctx, tx, p.OwnerID, 0)
		if qe := (*QuotaError)(nil); errors.As(err, &qe) {
			qe.Restoring = true
		}
		return err
	})
	if err != nil {
		return err
	}
	s.audit(ctx, u.ID, "restore", id, g.audit(nil))
	return nil
}

func restoreStep(ctx context.Context, p Page) audienceStep {
	return audienceStep{p.ID, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE pages SET inherit_access = 0 WHERE id = ?`, p.ID)
		return err
	}, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `UPDATE pages SET deleted_at = NULL, inherit_access = ? WHERE id = ?`, p.InheritAccess, p.ID)
		return err
	}}
}

var tabWhere = map[Tab]string{
	TabMine:   `p.owner_id = ? AND p.deleted_at IS NULL`,
	TabShared: `p.owner_id <> ? AND acc.share_rank IS NOT NULL AND p.deleted_at IS NULL`,
	TabTeam:   `p.owner_id <> ? AND acc.team_rank IS NOT NULL AND p.deleted_at IS NULL`,
	TabTrash:  `p.owner_id = ? AND p.deleted_at IS NOT NULL`,
	TabAll:    `p.deleted_at IS NULL AND (p.owner_id = ? OR acc.rank IS NOT NULL)`,
}

// List returns the tab's pages, pinned first then newest; a query keeps title or content matches, title matches first.
func (s *Service) List(ctx context.Context, u auth.User, f ListFilter) ([]Page, error) {
	ps, _, err := s.ListPart(ctx, u, f, Part{})
	return ps, err
}

// queryList runs the filter without its query text; with a limit it reads one page more, to tell whether any follow.
func (s *Service) queryList(ctx context.Context, u auth.User, f ListFilter, part Part) ([]Page, error) {
	where, ok := tabWhere[f.Tab]
	if !ok {
		return nil, fmt.Errorf("%w: tab %q", ErrInvalid, f.Tab)
	}
	if f.Outdated && u.External {
		return nil, nil
	}
	more, args, err := f.where(s.today())
	if err != nil {
		return nil, err
	}
	after, afterArgs, err := part.where()
	if err != nil {
		return nil, err
	}
	order, limit := `pin.user_id IS NULL, `, -1
	if part.IgnorePins {
		order = ""
	}
	if part.Limit > 0 {
		limit = part.Limit + 1
	}
	if f.Parent != "" {
		if _, err := s.authorize(ctx, u, f.Parent, RoleView); err != nil {
			return nil, err
		}
	}
	rows, err := s.db.QueryContext(ctx, pageSelect+`WHERE `+where+more+after+` ORDER BY `+order+`p.updated_at DESC, p.id LIMIT ?`,
		slices.Concat([]any{u.ID, u.ID, u.ID}, args, afterArgs, []any{limit})...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Page
	for rows.Next() {
		p, err := scanPage(rows, u)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// The pool has one connection: the search below needs it back.
	rows.Close()
	if err := s.attachOrganize(ctx, u, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ReadFiles returns every file of a version; version 0 means the current one. Who cannot edit a live page does not get its seed files, which
// keep text deleted since.
func (s *Service) ReadFiles(ctx context.Context, u auth.User, id string, version int) ([]File, error) {
	p, err := s.authorize(ctx, u, id, RoleView)
	if err != nil {
		return nil, err
	}
	if version == 0 {
		version = p.CurrentVersion
	}
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM page_versions WHERE page_id = ? AND version = ?`,
		id, version).Scan(&n); err != nil {
		return nil, err
	}
	if n == 0 {
		return nil, ErrNotFound
	}
	files, err := readTree(s.versionDir(id, version))
	return s.readable(p, files), err
}

// readable leaves out the seed files of a live version for who cannot edit the page.
func (s *Service) readable(p Page, files []File) []File {
	if p.MyRole >= RoleEdit || LiveKind(files, s.markers) == "" {
		return files
	}
	return slices.DeleteFunc(files, func(f File) bool {
		return slices.ContainsFunc(slices.Collect(maps.Values(s.seeds)), func(seed string) bool { return strings.EqualFold(f.Path, seed) })
	})
}

// PurgeTrash permanently removes pages trashed before olderThan, rows first, then folders.
func (s *Service) PurgeTrash(ctx context.Context, olderThan time.Time) (int, error) {
	rows, err := s.db.QueryContext(ctx, `DELETE FROM pages WHERE deleted_at IS NOT NULL AND deleted_at < ? RETURNING id`,
		olderThan.Unix())
	if err != nil {
		return 0, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return 0, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	var errs []error
	for _, id := range ids {
		// Synchronous, so the purged text leaves the disk even if the index queue is lost.
		errs = append(errs, s.index.Delete(ctx, id))
		s.accessChanged(id)
		s.indexChanged(id)
		errs = append(errs, os.RemoveAll(filepath.Join(s.dataDir, "pages", id)))
	}
	return len(ids), errors.Join(errs...)
}
