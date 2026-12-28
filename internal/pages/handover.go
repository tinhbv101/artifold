package pages

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"slices"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
)

// PublicSwitch matches a live record r of page p that shows the page's data, or takes answers or files, publicly, also
// while the page's latest version is plain and the record waits for the next live one.
const PublicSwitch = `r.coll = 'settings' AND r.deleted = 0 AND 1 IN (json_extract(r.data, '$.public'), json_extract(r.data, '$.files'))
	AND EXISTS (SELECT 1 FROM live_stores l WHERE l.page_id = p.id AND l.kind <> '' AND p.live_kind IN ('', l.kind))`

// LiveHandover is the live store's part of a handover; *live.Server satisfies it.
type LiveHandover interface {
	SeedPages(ctx context.Context, ids []string) error
	Handover(ctx context.Context, change func(off func(context.Context, *sql.Tx, []string) error) error) error
}

// HandoverRequest asks to give pages to another member. From set means every page of that member, trashed ones too, and
// is for the administrator; otherwise IDs are the caller's own pages, with Below also their subpages.
type HandoverRequest struct {
	IDs     []string
	Below   bool
	From    int64
	To      string
	Keep    Role
	Confirm string
}

// HandoverStops counts the pages on which something of the old owner ends.
type HandoverStops struct{ Links, Files, Sites, Public, Sources int }

func (s HandoverStops) Any() bool { return s != HandoverStops{} }

// HandoverHooks counts the old owner's own automations, webhooks and code host hooks on the pages: Run goes on under the
// role they keep, End stops.
type HandoverHooks struct{ Run, End int }

// HandoverPage is a page that changes hands.
type HandoverPage struct {
	ID, Title, LiveKind string
	Version             int
	Trashed, Paired     bool
	Link, Files, Site   bool
	Public, Sources     bool
	outside, review     bool
}

// Handover is what a request would do. Pages and Stay stay empty for an administrator, who gets numbers only; Used and
// Quota, the new owner's storage, stay 0 for anyone else. Size is the storage of the pages. Boards counts the task boards.
// Seals is set when an administrator gives away somebody else's pages: no owner sees the hours logged until then.
type Handover struct {
	From, To       auth.User
	FromMember     bool
	Seals          bool
	Boards         int
	Keep           Role
	Pages          []HandoverPage
	Stay           []string
	Count, Trashed int
	Paired, Opens  int
	Outside        int
	ReviewDays     int
	Stops          HandoverStops
	Hooks          HandoverHooks
	Size           int64
	Used, Quota    int64
	Over           bool
	Hash           string
	opened         []string
}

// HandoverChanged means the handover is not the one that was confirmed; nothing was changed.
type HandoverChanged struct{}

func (*HandoverChanged) Error() string { return "the handover needs a new confirmation" }

// HandoverEvent tells of a finished handover, once per request.
type HandoverEvent struct {
	Actor, From, To auth.User
	FromMember      bool
	Keep            Role
	Pages           []HandoverPage
	Stops           HandoverStops
	Hooks           HandoverHooks
}

// SetLive connects the live store; call it before serving.
func (s *Service) SetLive(l LiveStore) { s.live = l }

// OnHandover registers fn to run after pages changed owner.
func (s *Service) OnHandover(fn func(HandoverEvent)) { s.onHandover = fn }

type handoverDB interface {
	rowQuerier
	execer
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	PrepareContext(ctx context.Context, query string) (*sql.Stmt, error)
}

func jsonList(ids []string) string {
	b, _ := json.Marshal(append([]string{}, ids...))
	return string(b)
}

func pageIDsOf(ps []HandoverPage, keep func(HandoverPage) bool) []string {
	out := []string{}
	for _, p := range ps {
		if keep == nil || keep(p) {
			out = append(out, p.ID)
		}
	}
	return out
}

func untrashed(p HandoverPage) bool { return !p.Trashed }

// PlanHandover reports what HandOver would do now; its Hash is the confirmation HandOver asks for.
func (s *Service) PlanHandover(ctx context.Context, u auth.User, req HandoverRequest) (Handover, error) {
	h, err := s.planHandover(ctx, u, req)
	if req.From != 0 {
		h.Pages = nil
	}
	return h, err
}

func (s *Service) planHandover(ctx context.Context, u auth.User, req HandoverRequest) (Handover, error) {
	h, err := s.handoverIn(ctx, s.db, u, req)
	if err != nil {
		return Handover{}, err
	}
	if s.live != nil {
		if err := s.live.SeedPages(ctx, pageIDsOf(h.Pages, nil)); err != nil {
			return Handover{}, err
		}
		if h, err = s.handoverIn(ctx, s.db, u, req); err != nil {
			return Handover{}, err
		}
	}
	if req.Below && req.From == 0 {
		h.Stay, err = s.stayBelow(ctx, u, req.IDs)
	}
	return h, err
}

const chosenCTE = `WITH RECURSIVE sub(id, depth) AS (SELECT value, 0 FROM json_each(?1)
	UNION SELECT p.id, sub.depth + 1 FROM sub JOIN pages p ON p.parent_id = sub.id
		WHERE ?2 AND p.deleted_at IS NULL AND sub.depth < 20) `

func (s *Service) stayBelow(ctx context.Context, u auth.User, ids []string) ([]string, error) {
	return s.pageIDs(ctx, chosenCTE+`SELECT p.title FROM pages p WHERE p.id IN (SELECT id FROM sub) AND p.owner_id <> ?3
		AND EXISTS (SELECT 1 FROM page_access a WHERE a.page_id = p.id AND a.user_id = ?3) ORDER BY p.title, p.id`, jsonList(ids), true, u.ID)
}

const inheritingFrom = `WITH RECURSIVE sub(id) AS (SELECT value FROM json_each(?1)
	UNION SELECT p.id FROM sub JOIN pages p ON p.parent_id = sub.id WHERE p.inherit_access = 1)
	SELECT id FROM sub WHERE id NOT IN (SELECT value FROM json_each(?1))`

// opensBelow lists subpages that stay with their owners but open for editing to the new owner through inheritance.
func (h *Handover) opensBelow(ctx context.Context, db handoverDB) error {
	below, err := scanStrings(db.QueryContext(ctx, inheritingFrom+` ORDER BY id`, jsonList(pageIDsOf(h.Pages, untrashed))))
	if err != nil || len(below) == 0 {
		return err
	}
	rank, err := db.PrepareContext(ctx, accessRank)
	if err != nil {
		return err
	}
	defer rank.Close()
	for _, id := range below {
		var r Role
		if err := rank.QueryRowContext(ctx, id, h.To.ID).Scan(&r); err != nil {
			return err
		}
		if r < RoleEdit {
			h.opened = append(h.opened, id)
		}
	}
	h.Opens = len(h.opened)
	return nil
}

// hooks counts what of the old owner acts on the pages. A rule needs edit unless all it does is call a webhook or write to
// other pages.
func (h *Handover) hooks(ctx context.Context, db handoverDB) error {
	var writers, readers int
	if err := db.QueryRowContext(ctx, `WITH given AS MATERIALIZED (SELECT value AS id FROM json_each(?1)),
		rules AS (SELECT EXISTS (SELECT 1 FROM json_each(a.rule, '$.actions') x WHERE json_extract(x.value, '$.type') <> 'webhook'
			AND (json_extract(x.value, '$.type') IN ('notify', 'post_channel') OR COALESCE(json_extract(x.value, '$.page_id'), '') = ''
				OR json_extract(x.value, '$.page_id') IN (SELECT id FROM given))) AS writes
			FROM automations a WHERE a.owner_id = ?2 AND a.enabled = 1 AND a.paused = '' AND a.page_id IN (SELECT id FROM given))
		SELECT (SELECT count(*) FROM rules WHERE writes) +
			(SELECT count(*) FROM webhooks_in WHERE owner_id = ?2 AND paused = '' AND page_id IN (SELECT id FROM given)) +
			(SELECT count(*) FROM forge_hooks WHERE creator_id = ?2 AND paused = '' AND page_id IN (SELECT id FROM given)),
			(SELECT count(*) FROM rules WHERE NOT writes) +
			(SELECT count(*) FROM webhooks_out WHERE owner_id = ?2 AND page_id IN (SELECT id FROM given))`,
		jsonList(pageIDsOf(h.Pages, untrashed)), h.From.ID).Scan(&writers, &readers); err != nil {
		return err
	}
	switch h.Keep {
	case RoleEdit:
		h.Hooks.Run = writers + readers
	case RoleView:
		h.Hooks = HandoverHooks{Run: readers, End: writers}
	default:
		h.Hooks.End = writers + readers
	}
	return nil
}

func scanStrings(rows *sql.Rows, err error) ([]string, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// handoverSet returns the ids that change hands and those that only follow because a form and its answers stay together.
func handoverSet(ctx context.Context, db handoverDB, from int64, req HandoverRequest) (ids, paired []string, err error) {
	if req.From != 0 {
		ids, err = scanStrings(db.QueryContext(ctx, `SELECT id FROM pages WHERE owner_id = ?`, from))
		if err == nil && len(ids) == 0 {
			err = i18n.Wrap(ErrInvalid, "người này không có trang nào")
		}
		return ids, nil, err
	}
	ids, err = scanStrings(db.QueryContext(ctx, chosenCTE+`SELECT p.id FROM pages p WHERE p.id IN (SELECT id FROM sub)
		AND p.owner_id = ?3 AND p.deleted_at IS NULL`, jsonList(req.IDs), req.Below, from))
	if err != nil {
		return nil, nil, err
	}
	if len(req.IDs) == 0 {
		return nil, nil, i18n.Wrap(ErrInvalid, "hãy chọn ít nhất một trang")
	}
	if slices.ContainsFunc(req.IDs, func(id string) bool { return !slices.Contains(ids, id) }) {
		return nil, nil, i18n.Wrap(ErrInvalid, "có trang đã chọn không còn là của bạn hoặc đang trong thùng rác, hãy chọn lại")
	}
	both, err := scanStrings(db.QueryContext(ctx, `SELECT p.id FROM form_sheets f JOIN pages p ON p.id IN (f.form_id, f.sheet_id)
		WHERE (f.form_id IN (SELECT value FROM json_each(?1)) OR f.sheet_id IN (SELECT value FROM json_each(?1)))
		AND p.owner_id = ?2`, jsonList(ids), from))
	paired = slices.DeleteFunc(both, func(id string) bool { return slices.Contains(ids, id) })
	return append(ids, paired...), paired, err
}

func (s *Service) handoverUser(ctx context.Context, db handoverDB, where string, arg any) (u auth.User, member bool, err error) {
	err = db.QueryRowContext(ctx, `SELECT id, email, name, email = ?2 OR email IN (SELECT email FROM allowed_emails) FROM users WHERE `+where,
		arg, s.users.AdminEmail()).Scan(&u.ID, &u.Email, &u.Name, &member)
	return u, member, err
}

func (s *Service) handoverTo(ctx context.Context, db handoverDB, email string) (auth.User, error) {
	email = auth.NormalizeEmail(email)
	to, member, err := s.handoverUser(ctx, db, `email = ?1`, email)
	if errors.Is(err, sql.ErrNoRows) {
		err = db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM allowed_emails WHERE email = ?1)`, email).Scan(&member)
		if err == nil && member {
			return to, i18n.Wrap(ErrInvalid, "{0} chưa đăng nhập lần nào nên chưa nhận trang được", email)
		}
	}
	if err == nil && !member {
		err = i18n.Wrap(ErrInvalid, "chủ mới phải là thành viên đang hoạt động, không phải khách")
	}
	return to, err
}

// handoverIn works out a handover from the state db sees; inside a transaction it must not touch s.db.
func (s *Service) handoverIn(ctx context.Context, db handoverDB, u auth.User, req HandoverRequest) (Handover, error) {
	switch {
	case u.External:
		return Handover{}, ErrForbidden
	case req.From != 0 && !u.IsAdmin:
		return Handover{}, ErrNotFound
	case req.Keep > RoleEdit || req.Keep < RoleNone:
		return Handover{}, i18n.Wrap(ErrInvalid, "hãy chọn quyền chủ cũ giữ lại")
	}
	h := Handover{Keep: req.Keep}
	from := u.ID
	if req.From != 0 {
		from = req.From
	}
	h.Seals = from != u.ID
	var err error
	if h.From, h.FromMember, err = s.handoverUser(ctx, db, `id = ?1`, from); errors.Is(err, sql.ErrNoRows) {
		return h, ErrNotFound
	} else if err != nil {
		return h, err
	}
	if h.To, err = s.handoverTo(ctx, db, req.To); err != nil {
		return h, err
	}
	if h.To.ID == h.From.ID {
		return h, i18n.Wrap(ErrInvalid, "người này đang là chủ của các trang đó")
	}
	if !h.FromMember {
		h.Keep = RoleNone
	}
	ids, paired, err := handoverSet(ctx, db, from, req)
	if err != nil {
		return h, err
	}
	if err := h.load(ctx, db, ids); err != nil {
		return h, err
	}
	if err := errors.Join(h.opensBelow(ctx, db), h.hooks(ctx, db)); err != nil {
		return h, err
	}
	h.sum(paired)
	if req.From == 0 && h.Outside > 0 {
		return h, i18n.Wrap(ErrInvalid, "{0} không thuộc không gian làm việc của {1} trang trong số này; hãy nhờ quản trị viên thêm người đó vào không gian trước", h.To.Email, h.Outside)
	}
	if err := h.weigh(ctx, db); err != nil {
		return h, err
	}
	if req.From == 0 {
		h.Used, h.Quota = 0, 0
	}
	return h, nil
}

func (h *Handover) load(ctx context.Context, db handoverDB, ids []string) error {
	rows, err := db.QueryContext(ctx, `SELECT p.id, p.title, p.live_kind, p.current_version, p.deleted_at IS NOT NULL,
			EXISTS (SELECT 1 FROM page_links k WHERE k.page_id = p.id), p.attachments_public,
			EXISTS (SELECT 1 FROM site_pages e WHERE e.page_id = p.id),
			EXISTS (SELECT 1 FROM live_records r WHERE r.page_id = p.id AND `+PublicSwitch+`),
			EXISTS (SELECT 1 FROM page_data_sources d WHERE d.page_id = p.id),
			p.workspace_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM workspace_users w WHERE w.workspace_id = p.workspace_id AND w.user_id = ?2),
			EXISTS (SELECT 1 FROM page_freshness f WHERE f.page_id = p.id AND f.person_id = p.owner_id)
		FROM json_each(?1) j JOIN pages p ON p.id = j.value ORDER BY p.title, p.id`, jsonList(ids), h.To.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var p HandoverPage
		if err := rows.Scan(&p.ID, &p.Title, &p.LiveKind, &p.Version, &p.Trashed, &p.Link, &p.Files, &p.Site, &p.Public, &p.Sources, &p.outside, &p.review); err != nil {
			return err
		}
		h.Pages = append(h.Pages, p)
	}
	return rows.Err()
}

func (h *Handover) sum(paired []string) {
	add := func(n *int, on bool) {
		if on {
			*n++
		}
	}
	parts := []string{fmt.Sprint(h.From.ID, h.To.ID, h.Keep, h.Hooks, h.opened)}
	for i := range h.Pages {
		p := &h.Pages[i]
		p.Paired = slices.Contains(paired, p.ID)
		add(&h.Count, !p.Trashed)
		add(&h.Trashed, p.Trashed)
		add(&h.Paired, p.Paired)
		add(&h.Outside, p.outside)
		add(&h.ReviewDays, p.review)
		add(&h.Boards, p.LiveKind == "tasks")
		add(&h.Stops.Links, p.Link)
		add(&h.Stops.Files, p.Files)
		add(&h.Stops.Sites, p.Site)
		add(&h.Stops.Public, p.Public)
		add(&h.Stops.Sources, p.Sources)
		parts = append(parts, fmt.Sprint(p.ID, p.Trashed, p.Link, p.Files, p.Site, p.Public, p.Sources, p.outside, p.review))
	}
	slices.Sort(parts[1:])
	sum := sha256.Sum256([]byte(strings.Join(parts, "\n")))
	h.Hash = hex.EncodeToString(sum[:16])
}

var pagesBytes = `SELECT ` + strings.ReplaceAll(usageSQL, "p.owner_id = u.id", "p.id IN (SELECT value FROM json_each(?1))")

func (h *Handover) weigh(ctx context.Context, db handoverDB) error {
	if err := db.QueryRowContext(ctx, pagesBytes, jsonList(pageIDsOf(h.Pages, untrashed))).Scan(&h.Size); err != nil {
		return err
	}
	used, err := usageIn(ctx, db, h.To.ID)
	if err != nil {
		return err
	}
	h.Used = used + h.Size
	h.Quota, err = quotaIn(ctx, db, h.To.ID)
	h.Over = h.Quota > 0 && h.Used > h.Quota
	return err
}

// HandOver gives the pages to the new owner in one transaction. It fails with *HandoverChanged unless req.Confirm is the
// Hash of what it is about to do.
func (s *Service) HandOver(ctx context.Context, u auth.User, req HandoverRequest) (Handover, error) {
	h, err := s.planHandover(ctx, u, req)
	if err != nil {
		return Handover{}, err
	}
	if h.Hash != req.Confirm {
		return Handover{}, &HandoverChanged{}
	}
	change := func(off func(context.Context, *sql.Tx, []string) error) error {
		var err error
		h, err = s.handOverIn(ctx, u, req, off)
		return err
	}
	if s.live != nil {
		err = s.live.Handover(ctx, change)
	} else {
		err = change(func(context.Context, *sql.Tx, []string) error { return nil })
	}
	if err != nil {
		return Handover{}, err
	}
	s.handedOver(context.WithoutCancel(ctx), u, h)
	if req.From != 0 {
		h.Pages = nil
	}
	return h, nil
}

func (s *Service) handOverIn(ctx context.Context, u auth.User, req HandoverRequest, off func(context.Context, *sql.Tx, []string) error) (Handover, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Handover{}, err
	}
	defer tx.Rollback()
	h, err := s.handoverIn(ctx, tx, u, req)
	if err != nil {
		return h, err
	}
	if h.Hash != req.Confirm {
		return h, &HandoverChanged{}
	}
	if req.From == 0 && h.Over {
		return h, i18n.Wrap(ErrInvalid, "các trang này cần {0}, vượt quá dung lượng còn lại của {1}; hãy bớt trang hoặc nhờ quản trị viên", HumanBytes(h.Size), h.To.Email)
	}
	ids := pageIDsOf(h.Pages, nil)
	if err := off(ctx, tx, ids); err != nil {
		return h, err
	}
	if err := giveAway(ctx, tx, h, jsonList(ids)); err != nil {
		return h, err
	}
	if err := s.auditHandover(ctx, tx, u, h); err != nil {
		return h, err
	}
	return h, tx.Commit()
}

// auditHandover writes the entries in the handover's own transaction, so no page changes owner without one.
func (s *Service) auditHandover(ctx context.Context, tx *sql.Tx, u auth.User, h Handover) error {
	type entry struct {
		Page    string         `json:"page"`
		Details map[string]any `json:"details"`
	}
	list := make([]entry, len(h.Pages))
	for i, p := range h.Pages {
		list[i] = entry{p.ID, p.audit(map[string]any{"from": h.From.Email, "to": h.To.Email, "keep": h.Keep.String()})}
	}
	entries, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_log(at, actor_id, action, page_id, details)
		SELECT ?, ?, 'owner_change', json_extract(value, '$.page'), json_extract(value, '$.details') FROM json_each(?)`, s.now().Unix(), u.ID, string(entries))
	return err
}

func giveAway(ctx context.Context, tx *sql.Tx, h Handover, ids string) error {
	const in = ` IN (SELECT value FROM json_each(?1))`
	for _, st := range []struct {
		query string
		args  []any
	}{
		{`UPDATE pages SET owner_id = ?2, attachments_public = 0, editors_lock = 0, locked_by = NULL WHERE id` + in, []any{h.To.ID}},
		{`DELETE FROM page_links WHERE page_id` + in, nil},
		{`DELETE FROM page_link_saved WHERE page_id` + in, nil},
		{`UPDATE sites SET home_page = '' WHERE home_page` + in, nil},
		{`DELETE FROM site_pages WHERE page_id` + in, nil},
		{`DELETE FROM page_data_sources WHERE page_id` + in, nil},
		{`DELETE FROM retention_warnings WHERE page_id` + in, nil},
		{`DELETE FROM form_sheets WHERE (form_id` + in + `) <> (sheet_id` + in + `)`, nil},
		{`UPDATE page_freshness SET person_id = ?2, told_day = CASE told_id WHEN ?2 THEN told_day ELSE '' END WHERE person_id = ?3 AND page_id` + in, []any{h.To.ID, h.From.ID}},
		{`UPDATE time_log SET sealed = 1 WHERE ?2 AND page_id` + in, []any{h.Seals}},
		{`UPDATE time_clocks SET sealed = 1 WHERE ?2 AND page_id` + in, []any{h.Seals}},
		{`UPDATE form_requests SET told_step = 0 WHERE status = 'running' AND form_id` + in, nil},
		{`DELETE FROM notifications WHERE user_id = ?2 AND page_id` + in + `
			AND kind IN ('access_request', 'approval_stuck', 'retention', 'audience', 'review_day')`, []any{h.From.ID}},
		{`DELETE FROM page_shares WHERE page_id` + in + ` AND email IN (?2, ?3)`, []any{h.To.Email, h.From.Email}},
	} {
		if _, err := tx.ExecContext(ctx, st.query, append([]any{ids}, st.args...)...); err != nil {
			return err
		}
	}
	if h.Keep == RoleNone {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO page_shares(page_id, email, role) SELECT value, ?2, ?3 FROM json_each(?1)`, ids, h.From.Email, h.Keep.String())
	return err
}

func (s *Service) handedOver(ctx context.Context, u auth.User, h Handover) {
	ids := pageIDsOf(h.Pages, nil)
	below, err := s.pageIDs(ctx, inheritingFrom, jsonList(ids))
	if err != nil {
		log.Printf("inheriting subpages of a handover: %v", err)
	}
	if s.onAccess != nil {
		for _, id := range append(slices.Clone(ids), below...) {
			s.onAccess(id)
		}
	}
	for _, p := range h.Pages {
		s.indexChanged(p.ID)
	}
	for _, id := range h.opened {
		owner, _, err := s.OwnerVersion(ctx, id)
		if err != nil {
			log.Printf("opened subpage %s: %v", id, err)
		} else if s.onSubpageOpened != nil && owner != u.ID && owner != h.To.ID {
			s.onSubpageOpened(id, "", owner, u)
		}
	}
	if s.onHandover != nil {
		s.onHandover(HandoverEvent{Actor: u, From: h.From, To: h.To, FromMember: h.FromMember, Keep: h.Keep, Pages: h.Pages, Stops: h.Stops, Hooks: h.Hooks})
	}
}

func (p HandoverPage) audit(details map[string]any) map[string]any {
	var stopped []string
	for name, on := range map[string]bool{"public_link": p.Link, "public_files": p.Files, "site": p.Site, "public_data": p.Public, "data_sources": p.Sources} {
		if on {
			stopped = append(stopped, name)
		}
	}
	if len(stopped) > 0 {
		slices.Sort(stopped)
		details["stopped"] = stopped
	}
	return details
}

// StillOwner stops a write that was allowed before the page changed hands.
func StillOwner(ctx context.Context, q rowQuerier, id string, userID int64) error {
	var ok bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pages WHERE id = ? AND owner_id = ?)`, id, userID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrForbidden
	}
	return nil
}

// asOwner runs one write unless the page changed hands since u was let in.
func (s *Service) asOwner(ctx context.Context, u auth.User, id, query string, args ...any) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := StillOwner(ctx, tx, id, u.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return err
	}
	return tx.Commit()
}
