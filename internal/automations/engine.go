package automations

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
)

const maxCommentRunes = 1000

var weekdays = []string{"Chủ nhật", "Thứ hai", "Thứ ba", "Thứ tư", "Thứ năm", "Thứ sáu", "Thứ bảy"}

func (s *Service) enqueue(j job) {
	select {
	case s.queue <- j:
	default:
		log.Printf("automations: queue full, dropped %s on %s", j.ev.Type, j.ev.PageID)
	}
}

// Publish queues a bus event without blocking; events caused by automations are dropped so rules never chain.
func (s *Service) Publish(ev events.Event) {
	if ev.Source == live.SourceAutomation || ev.Type == events.FormResponse {
		return
	}
	s.enqueue(job{ev: ev})
}

// FormResponse queues a form submission for form.response rules without blocking; the answers never go on the event
// bus and fill answer_N fields only for rules whose owner can edit the form.
func (s *Service) FormResponse(pageID string, actorID int64, answers map[string]json.RawMessage) {
	s.enqueue(job{ev: events.Event{Type: events.FormResponse, PageID: pageID, ActorID: actorID, At: s.d.Now(),
		Data: map[string]any{answersKey: answers}}})
}

const answersKey = "\x00answers"

// answerFields adds answer_1… (questions in form order, headings skipped) when uid can edit the form.
func (s *Service) answerFields(ctx context.Context, uid int64, pageID string, raw map[string]json.RawMessage, p map[string]string) {
	pg, err := s.d.Pages.Access(ctx, uid, pageID)
	if err != nil || pg.MyRole < pages.RoleEdit {
		return
	}
	v, err := s.d.Live.View(ctx, uid, pageID, form.Kind.Name)
	if err != nil {
		return
	}
	n := 0
	for _, f := range form.Load(v.Records).Fields {
		if f.Type == "heading" {
			continue
		}
		n++
		var val any
		if json.Unmarshal(raw[f.ID], &val) != nil {
			continue
		}
		p["answer_"+strconv.Itoa(n)] = clamp(oneLine(answerText(val)), maxAnswerRunes)
	}
}

const maxAnswerRunes = 500

func answerText(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case []any:
		parts := make([]string, 0, len(v))
		for _, x := range v {
			parts = append(parts, answerText(x))
		}
		return strings.Join(parts, ", ")
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case nil:
		return ""
	}
	return fmt.Sprint(v)
}

// Comment queues a new comment for keyword rules without blocking; its text never goes on the event bus.
func (s *Service) Comment(pageID string, actorID int64, text string) {
	if r := []rune(text); len(r) > maxCommentRunes {
		text = string(r[:maxCommentRunes])
	}
	s.enqueue(job{ev: events.Event{Type: TriggerComment, PageID: pageID, ActorID: actorID, At: s.d.Now(), Data: map[string]any{"comment": text}}})
}

// Run handles queued jobs with a fixed pool of workers and checks schedules every minute until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case j := <-s.queue:
					s.handle(ctx, j)
				}
			}
		}()
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case now := <-t.C:
			s.Tick(ctx, now)
		}
	}
}

func (s *Service) handle(ctx context.Context, j job) {
	var list []row
	var err error
	if j.rule != 0 {
		list, err = s.rules(ctx, `WHERE a.id = ? AND a.enabled = 1 AND a.paused = ''`, j.rule)
	} else {
		list, err = s.rules(ctx, `WHERE a.enabled = 1 AND a.paused = '' AND a.trigger_type = ?
			AND (a.page_id = ? OR a.workspace_id = (SELECT workspace_id FROM pages WHERE id = ?)) ORDER BY a.id`, j.ev.Type, j.ev.PageID, j.ev.PageID)
	}
	if err != nil {
		log.Printf("automations %s: %v", j.ev.Type, err)
		return
	}
	for _, r := range list {
		if r.Trigger.Type == TriggerComment && !strings.Contains(strings.ToLower(fmt.Sprint(j.ev.Data["comment"])), strings.ToLower(r.Trigger.Keyword)) {
			continue
		}
		s.runRule(ctx, r, j.ev)
	}
}

func (s *Service) capped(ctx context.Context, r row, cause string) (bool, error) {
	since := s.d.Now().Add(-time.Hour).Unix()
	var runs, notes int
	err := s.d.DB.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE status IN ('ok', 'error')), count(*) FILTER (WHERE status = 'capped')
		FROM automation_runs WHERE rule_id = ? AND at > ?`, r.ID, since).Scan(&runs, &notes)
	if err != nil || runs < MaxRunsPerHour {
		return false, err
	}
	if notes == 0 {
		s.logRun(ctx, r.ID, cause, StatusCapped, fmt.Sprintf("Đã chạy %d lần trong một giờ; tạm bỏ qua", MaxRunsPerHour))
	}
	return true, nil
}

// owner loads the rule owner and re-checks the rule's scope; why is set when access to it is gone.
func (s *Service) owner(ctx context.Context, r row) (u auth.User, why string, err error) {
	if u, err = s.d.Users.UserByID(ctx, r.owner); err != nil {
		return u, "", err
	}
	if r.PageID != "" {
		if _, err := s.d.Pages.Access(ctx, u.ID, r.PageID); errors.Is(err, pages.ErrNotFound) {
			return u, "người tạo không còn quyền xem trang", nil
		} else if err != nil {
			return u, "", err
		}
	}
	if r.WorkspaceID != 0 {
		_, ok, err := s.inWorkspace(ctx, u, r.WorkspaceID)
		if err != nil || !ok {
			return u, "người tạo không còn thuộc không gian", err
		}
	}
	return u, "", nil
}

func (s *Service) runRule(ctx context.Context, r row, ev events.Event) {
	if ev.PageID != "" && ev.PageID != r.PageID {
		if _, err := s.d.Pages.Access(ctx, r.owner, ev.PageID); err != nil {
			if !errors.Is(err, pages.ErrNotFound) {
				log.Printf("automation %d access: %v", r.ID, err)
			}
			return
		}
	}
	payload := s.payload(ctx, r, ev)
	if !matches(r.Conditions, payload) {
		return
	}
	capped, err := s.capped(ctx, r, ev.Type)
	if err != nil || capped {
		if err != nil {
			log.Printf("automation %d: %v", r.ID, err)
		}
		return
	}
	u, why, err := s.owner(ctx, r)
	if err != nil {
		s.logRun(ctx, r.ID, ev.Type, StatusError, "Lỗi máy chủ")
		log.Printf("automation %d owner: %v", r.ID, err)
		return
	}
	if why != "" {
		s.pause(ctx, r, ev.PageID, ev.Type, why)
		return
	}
	actx := live.WithSource(ctx, live.SourceAutomation)
	var failed []string
	for i, a := range r.Actions {
		err := s.act(actx, u, r, ev, a, payload)
		ownTarget := a.PageID != "" || r.PageID != ""
		if ownTarget && (errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden)) {
			s.pause(ctx, r, ev.PageID, ev.Type, label(Actions, a.Type)+": người tạo không còn quyền với trang hoặc mục đích")
			return
		}
		if err != nil {
			failed = append(failed, fmt.Sprintf("%d. %s: %v", i+1, label(Actions, a.Type), err))
		}
	}
	if len(failed) > 0 {
		s.logRun(ctx, r.ID, ev.Type, StatusError, strings.Join(failed, "; "))
		return
	}
	s.logRun(ctx, r.ID, ev.Type, StatusOK, "")
}

func (s *Service) payload(ctx context.Context, r row, ev events.Event) map[string]string {
	at := ev.At
	if at.IsZero() {
		at = s.d.Now()
	}
	at = at.In(Zone)
	p := map[string]string{"rule": r.Name, "event": label(Triggers, ev.Type), "date": at.Format(tasks.DateLayout), "time": at.Format("15:04")}
	for k, v := range ev.Data {
		switch v := v.(type) {
		case string:
			p[k] = v
		case int, int64, float64, bool:
			p[k] = answerText(v)
		}
	}
	pageID := cmp.Or(ev.PageID, r.PageID)
	if raw, ok := ev.Data[answersKey].(map[string]json.RawMessage); ok && ev.Type == events.FormResponse && pageID != "" {
		s.answerFields(ctx, r.owner, pageID, raw, p)
	}
	if pageID != "" {
		p["page_id"], p["page_url"] = pageID, strings.TrimRight(s.d.AppOrigin, "/")+"/a/"+pageID
		if pg, err := s.d.Pages.Access(ctx, r.owner, pageID); err == nil {
			p["page_title"] = pg.Title
		}
	}
	if ev.ActorID > 0 {
		if u, err := s.d.Users.UserByID(ctx, ev.ActorID); err == nil {
			p["actor_name"] = cmp.Or(u.Name, u.Email)
		}
	}
	if ids, ok := ev.Data["assignees"].([]int64); ok {
		var names []string
		for _, id := range ids {
			if u, err := s.d.Users.UserByID(ctx, id); err == nil {
				names = append(names, cmp.Or(u.Name, u.Email))
			}
		}
		p["assignee_names"] = strings.Join(names, ", ")
	}
	return p
}

// occurrence is the latest time at or before now when t fires, in Zone.
func occurrence(t Trigger, now time.Time) time.Time {
	local := now.In(Zone)
	hh, _ := strconv.Atoi(t.At[:2])
	mm, _ := strconv.Atoi(t.At[3:])
	at := time.Date(local.Year(), local.Month(), local.Day(), hh, mm, 0, 0, Zone)
	if at.After(local) {
		at = at.AddDate(0, 0, -1)
	}
	if t.Every == "weekly" {
		at = at.AddDate(0, 0, -((int(at.Weekday()) - t.Weekday + 7) % 7))
	}
	return at
}

// Tick queues schedule and due-date rules whose time came since they last ran; each occurrence fires once.
func (s *Service) Tick(ctx context.Context, now time.Time) {
	list, err := s.rules(ctx, `WHERE a.enabled = 1 AND a.paused = '' AND a.trigger_type IN (?, ?)`, TriggerSchedule, events.TaskDue)
	if err != nil {
		log.Printf("automations tick: %v", err)
		return
	}
	for _, r := range list {
		occ := occurrence(r.Trigger, now)
		if occ.Unix() <= r.lastTick || occ.Before(r.CreatedAt) {
			continue
		}
		if _, err := s.d.DB.ExecContext(ctx, `UPDATE automations SET last_tick = ? WHERE id = ?`, now.Unix(), r.ID); err != nil {
			log.Printf("automation %d tick: %v", r.ID, err)
			continue
		}
		if r.Trigger.Type == TriggerSchedule {
			s.enqueue(job{rule: r.ID, ev: events.Event{Type: TriggerSchedule, PageID: r.PageID, At: now,
				Data: map[string]any{"weekday": weekdays[occ.Weekday()]}}})
			continue
		}
		s.dueCards(ctx, r, now)
	}
}

func (s *Service) dueCards(ctx context.Context, r row, now time.Time) {
	v, err := s.d.Live.View(ctx, r.owner, r.PageID, tasks.Kind.Name)
	if errors.Is(err, pages.ErrNotFound) {
		s.pause(ctx, r, "", events.TaskDue, "người tạo không còn quyền xem bảng việc")
		return
	}
	if err != nil {
		log.Printf("automation %d due: %v", r.ID, err)
		return
	}
	today := now.In(Zone).Format(tasks.DateLayout)
	b := tasks.Load(v.Records)
	for _, col := range b.Columns() {
		if col.IsDone() {
			continue
		}
		for _, c := range b.Cards(col.ID) {
			if c.Due == today {
				s.enqueue(job{rule: r.ID, ev: events.Event{Type: events.TaskDue, PageID: r.PageID, At: now, Data: map[string]any{
					"card_id": c.ID, "card_title": c.Title, "due": c.Due, "column": col.ID, "column_title": col.Title}}})
			}
		}
	}
}

// Pending is how many jobs wait in the queue.
func (s *Service) Pending() int { return len(s.queue) }
