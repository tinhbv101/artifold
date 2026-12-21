package automations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"time"

	"teampages/internal/auth"
	"teampages/internal/channels"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/pages"
)

const (
	queueSize = 500
	workers   = 2
	maxRuns   = 200
)

// Notifier is satisfied by *notify.Service.
type Notifier interface {
	Automation(ctx context.Context, pageID string, ownerID int64, users []int64, msg string) (int, error)
	AutomationNotice(ctx context.Context, ownerID int64, pageID, msg string) error
}

// Poster is satisfied by *channels.Service.
type Poster interface {
	List(ctx context.Context) ([]channels.Channel, error)
	Post(ctx context.Context, id int64, text string) error
}

// Sender is satisfied by *webhooks.Service.
type Sender interface {
	SendAutomation(ctx context.Context, owner, id int64, ev events.Event) error
}

type Deps struct {
	DB        *sql.DB
	Pages     *pages.Service
	Live      *live.Server
	Users     *auth.Store
	Notify    Notifier
	Channels  Poster
	Webhooks  Sender
	AppOrigin string
	Now       func() time.Time
}

type job struct {
	ev   events.Event
	rule int64
}

type Service struct {
	d     Deps
	queue chan job
}

func New(d Deps) *Service {
	return &Service{d: d, queue: make(chan job, queueSize)}
}

type spec struct {
	Trigger    Trigger     `json:"trigger"`
	Conditions []Condition `json:"conditions,omitempty"`
	Actions    []Action    `json:"actions"`
}

const ruleSelect = `SELECT a.id, a.owner_id, COALESCE(a.page_id, ''), COALESCE(p.title, ''), COALESCE(a.workspace_id, 0), COALESCE(w.name, ''),
	a.name, a.rule, a.enabled, a.paused, a.last_tick, a.created_at FROM automations a
	LEFT JOIN pages p ON p.id = a.page_id LEFT JOIN workspaces w ON w.id = a.workspace_id `

type row struct {
	Rule
	owner    int64
	lastTick int64
}

func scanRule(sc interface{ Scan(...any) error }) (row, error) {
	var r row
	var raw string
	var created int64
	if err := sc.Scan(&r.ID, &r.owner, &r.PageID, &r.PageTitle, &r.WorkspaceID, &r.WorkspaceName, &r.Name, &raw, &r.Enabled, &r.Paused,
		&r.lastTick, &created); err != nil {
		return r, err
	}
	var sp spec
	if err := json.Unmarshal([]byte(raw), &sp); err != nil {
		return r, err
	}
	r.Trigger, r.Conditions, r.Actions = sp.Trigger, sp.Conditions, sp.Actions
	r.CreatedAt = time.Unix(created, 0).UTC()
	return r, nil
}

func (s *Service) rules(ctx context.Context, where string, args ...any) ([]row, error) {
	rows, err := s.d.DB.QueryContext(ctx, ruleSelect+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []row
	for rows.Next() {
		r, err := scanRule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) List(ctx context.Context, uid int64) ([]Rule, error) {
	rows, err := s.rules(ctx, `WHERE a.owner_id = ? ORDER BY a.id`, uid)
	out := make([]Rule, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.Rule)
	}
	return out, err
}

func (s *Service) owned(ctx context.Context, uid, id int64) (row, error) {
	r, err := scanRule(s.d.DB.QueryRowContext(ctx, ruleSelect+`WHERE a.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && r.owner != uid) {
		return row{}, pages.ErrNotFound
	}
	return r, err
}

func (s *Service) Get(ctx context.Context, uid, id int64) (Rule, error) {
	r, err := s.owned(ctx, uid, id)
	return r.Rule, err
}

func (s *Service) inWorkspace(ctx context.Context, u auth.User, wsID int64) (string, bool, error) {
	list, err := s.d.Pages.Workspaces(ctx, u)
	if err != nil {
		return "", false, err
	}
	for _, w := range list {
		if w.ID == wsID {
			return w.Name, true, nil
		}
	}
	return "", false, nil
}

// checkTargets confirms u can reach the rule's scope and every page, channel and webhook its actions name.
func (s *Service) checkTargets(ctx context.Context, u auth.User, r *Rule) error {
	if r.PageID != "" {
		p, err := s.d.Pages.Access(ctx, u.ID, r.PageID)
		if err != nil {
			return err
		}
		r.PageTitle = p.Title
	} else {
		name, ok, err := s.inWorkspace(ctx, u, r.WorkspaceID)
		if err != nil {
			return err
		}
		if !ok {
			return pages.ErrNotFound
		}
		r.WorkspaceName = name
	}
	for _, a := range r.Actions {
		if (a.Type == ActNotify || a.Type == ActPostChannel) && r.PageID != "" {
			if err := s.canEdit(ctx, u.ID, r.PageID); err != nil {
				return err
			}
		}
		if a.PageID != "" {
			if _, err := s.d.Pages.Access(ctx, u.ID, a.PageID); err != nil {
				return err
			}
		}
		if a.Type == ActPostChannel {
			if err := s.channelAllowed(ctx, u, a.ChannelID); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) channelAllowed(ctx context.Context, u auth.User, id int64) error {
	list, err := s.d.Channels.List(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.ID != id {
			continue
		}
		if c.WorkspaceID == 0 {
			return nil
		}
		if _, ok, err := s.inWorkspace(ctx, u, c.WorkspaceID); err != nil || ok {
			return err
		}
		break
	}
	return invalid("không có kênh này hoặc bạn không thuộc không gian của kênh")
}

func (s *Service) save(ctx context.Context, u auth.User, in Rule) (Rule, []byte, error) {
	r, err := cleanRule(in)
	if err != nil {
		return r, nil, err
	}
	if err := s.checkTargets(ctx, u, &r); err != nil {
		return r, nil, err
	}
	raw, err := json.Marshal(spec{r.Trigger, r.Conditions, r.Actions})
	return r, raw, err
}

func nullPage(id string) sql.NullString { return sql.NullString{String: id, Valid: id != ""} }
func nullWS(id int64) sql.NullInt64     { return sql.NullInt64{Int64: id, Valid: id != 0} }

func (s *Service) Create(ctx context.Context, u auth.User, in Rule) (Rule, error) {
	r, raw, err := s.save(ctx, u, in)
	if err != nil {
		return r, err
	}
	var n int
	if err := s.d.DB.QueryRowContext(ctx, `SELECT count(*) FROM automations WHERE owner_id = ?`, u.ID).Scan(&n); err != nil {
		return r, err
	}
	if n >= maxRulesPerUser {
		return r, invalid("mỗi người tạo tối đa %d quy tắc", maxRulesPerUser)
	}
	now := s.d.Now().Unix()
	r.Enabled, r.Paused, r.CreatedAt = true, "", time.Unix(now, 0).UTC()
	err = s.d.DB.QueryRowContext(ctx, `INSERT INTO automations(owner_id, page_id, workspace_id, name, rule, trigger_type, last_tick, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?) RETURNING id`, u.ID, nullPage(r.PageID), nullWS(r.WorkspaceID), r.Name, string(raw), r.Trigger.Type, now, now).Scan(&r.ID)
	return r, err
}

// Update replaces a rule's settings; a saved rule passed the access checks again, so any pause is lifted.
func (s *Service) Update(ctx context.Context, u auth.User, id int64, in Rule) (Rule, error) {
	old, err := s.owned(ctx, u.ID, id)
	if err != nil {
		return Rule{}, err
	}
	r, raw, err := s.save(ctx, u, in)
	if err != nil {
		return r, err
	}
	r.ID, r.Enabled, r.CreatedAt = id, old.Enabled, old.CreatedAt
	_, err = s.d.DB.ExecContext(ctx, `UPDATE automations SET page_id = ?, workspace_id = ?, name = ?, rule = ?, trigger_type = ?, paused = '', last_tick = ?
		WHERE id = ? AND owner_id = ?`, nullPage(r.PageID), nullWS(r.WorkspaceID), r.Name, string(raw), r.Trigger.Type, s.d.Now().Unix(), id, u.ID)
	return r, err
}

func (s *Service) Delete(ctx context.Context, uid, id int64) error {
	res, err := s.d.DB.ExecContext(ctx, `DELETE FROM automations WHERE id = ? AND owner_id = ?`, id, uid)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return pages.ErrNotFound
	}
	return nil
}

// SetEnabled turns a rule on or off; turning it on re-checks access and clears a pause.
func (s *Service) SetEnabled(ctx context.Context, u auth.User, id int64, on bool) error {
	r, err := s.owned(ctx, u.ID, id)
	if err != nil {
		return err
	}
	if on {
		if err := s.checkTargets(ctx, u, &r.Rule); err != nil {
			return err
		}
	}
	_, err = s.d.DB.ExecContext(ctx, `UPDATE automations SET enabled = ?, paused = CASE WHEN ? THEN '' ELSE paused END, last_tick = ? WHERE id = ?`,
		on, on, s.d.Now().Unix(), id)
	return err
}

func (s *Service) Runs(ctx context.Context, uid, id int64) ([]Run, error) {
	if _, err := s.owned(ctx, uid, id); err != nil {
		return nil, err
	}
	rows, err := s.d.DB.QueryContext(ctx, `SELECT id, at, cause, status, error FROM automation_runs WHERE rule_id = ? ORDER BY id DESC LIMIT ?`, id, maxRuns)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Run{}
	for rows.Next() {
		var r Run
		var at int64
		if err := rows.Scan(&r.ID, &at, &r.Cause, &r.Status, &r.Error); err != nil {
			return nil, err
		}
		r.At = time.Unix(at, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Service) logRun(ctx context.Context, id int64, cause, status, msg string) {
	if len([]rune(msg)) > 500 {
		msg = string([]rune(msg)[:500])
	}
	if _, err := s.d.DB.ExecContext(ctx, `INSERT INTO automation_runs(rule_id, at, cause, status, error) VALUES (?, ?, ?, ?, ?)`,
		id, s.d.Now().Unix(), cause, status, msg); err != nil {
		log.Printf("automation %d log: %v", id, err)
	}
}

// Purge drops run log entries older than 30 days.
func (s *Service) Purge(ctx context.Context, now time.Time) error {
	_, err := s.d.DB.ExecContext(ctx, `DELETE FROM automation_runs WHERE at < ?`, now.Add(-runRetention).Unix())
	return err
}

// pause stops a rule whose owner lost access and tells the owner, naming pageID when there is one.
func (s *Service) pause(ctx context.Context, r row, pageID, cause, why string) {
	if _, err := s.d.DB.ExecContext(ctx, `UPDATE automations SET paused = ? WHERE id = ?`, why, r.ID); err != nil {
		log.Printf("automation %d pause: %v", r.ID, err)
	}
	s.logRun(ctx, r.ID, cause, StatusPaused, why)
	if pageID == "" {
		pageID = r.PageID
	}
	if pageID == "" {
		return
	}
	if err := s.d.Notify.AutomationNotice(ctx, r.owner, pageID, "Quy tắc “"+r.Name+"” đã tạm dừng: "+why); err != nil {
		log.Printf("automation %d notice: %v", r.ID, err)
	}
}
