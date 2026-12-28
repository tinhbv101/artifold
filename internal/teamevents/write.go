package teamevents

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"slices"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

type outcome struct {
	event Event
	notes []notify.Note
	audit func(context.Context)

	was     string
	changes []notify.Note
}

func (s *Service) finish(ctx context.Context, o outcome) {
	if o.audit != nil {
		o.audit(ctx)
	}
	if notes := slices.Concat(o.notes, s.pushes.allow(o.was, o.event.ID, o.changes, s.d.Now())); len(notes) > 0 {
		s.d.Push(notes)
	}
}

func (s *Service) inTx(ctx context.Context, do func(*sql.Tx) (outcome, error)) (Event, error) {
	tx, err := s.d.DB.BeginTx(ctx, nil)
	if err != nil {
		return Event{}, err
	}
	defer tx.Rollback()
	o, err := do(tx)
	if err != nil {
		return Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return Event{}, err
	}
	s.finish(ctx, o)
	return o.event, nil
}

// Create adds an event and invites its people.
func (s *Service) Create(ctx context.Context, u auth.User, in Input) (Event, error) {
	e, err := s.inTx(ctx, func(tx *sql.Tx) (outcome, error) { return s.create(ctx, tx, u, in) })
	if err != nil {
		return Event{}, err
	}
	return s.Get(ctx, u, e.ID, "")
}

// CreateTx is Create inside the caller's transaction, which it never leaves. The caller runs committed once the
// transaction is committed: it writes the audit log and pushes the invitations stored with the event. After an error the
// caller must roll back, since part of the event may be stored.
func (s *Service) CreateTx(ctx context.Context, tx *sql.Tx, u auth.User, in Input) (id string, committed func(), err error) {
	o, err := s.create(ctx, tx, u, in)
	if err != nil {
		return "", nil, err
	}
	return o.event.ID, func() { s.finish(ctx, o) }, nil
}

func (s *Service) create(ctx context.Context, tx *sql.Tx, u auth.User, in Input) (outcome, error) {
	if err := s.member(ctx, tx, u); err != nil {
		return outcome{}, err
	}
	e, err := build(in, 0)
	if err != nil {
		return outcome{}, err
	}
	if err := s.inWorkspace(ctx, tx, u, in.Workspace); err != nil {
		return outcome{}, err
	}
	if err := canOpen(ctx, tx, u, in.Page); err != nil {
		return outcome{}, err
	}
	people := with(in.People, u.ID)
	if err := s.invitable(ctx, tx, in.Workspace, people); err != nil {
		return outcome{}, err
	}
	now := s.d.Now()
	if err := roomFor(ctx, tx, u, now); err != nil {
		return outcome{}, err
	}
	e.ID, e.authorID = rand.Text(), u.ID
	if err := s.insert(ctx, tx, &e, now, now); err != nil {
		return outcome{}, err
	}
	if err := setPeople(ctx, tx, e.ID, people, map[int64]string{u.ID: Yes}); err != nil {
		return outcome{}, err
	}
	notes, err := s.tell(ctx, tx, u, e, notify.EventAsked, without(people, u.ID))
	return outcome{event: e, notes: notes, audit: s.auditor(u, nil, &e, true)}, err
}

func (s *Service) member(ctx context.Context, tx *sql.Tx, u auth.User) error {
	found, err := s.Eligible(ctx, tx, 0, []int64{u.ID})
	if err != nil {
		return err
	}
	if u.External || len(found) == 0 {
		return pages.ErrNotFound
	}
	return nil
}

func (s *Service) inWorkspace(ctx context.Context, tx *sql.Tx, u auth.User, workspace int64) error {
	found, err := s.Eligible(ctx, tx, workspace, []int64{u.ID})
	if err == nil && len(found) == 0 {
		err = pages.ErrNotFound
	}
	return err
}

func (s *Service) invitable(ctx context.Context, tx *sql.Tx, workspace int64, ids []int64) error {
	if len(ids) > MaxPeople {
		return tooManyPeople()
	}
	found, err := s.Eligible(ctx, tx, workspace, ids)
	if err == nil && len(found) != len(ids) {
		err = i18n.Wrap(pages.ErrInvalid, "chỉ mời được thành viên thấy được sự kiện: người trong đội, hoặc người trong không gian đã chọn")
	}
	return err
}

func canOpen(ctx context.Context, tx *sql.Tx, u auth.User, pageID string) error {
	open, err := opens(ctx, tx, u, pageID)
	if err == nil && !open {
		err = i18n.Wrap(pages.ErrInvalid, "không có trang này, hoặc bạn không mở được nó")
	}
	return err
}

func opens(ctx context.Context, tx *sql.Tx, u auth.User, pageID string) (open bool, err error) {
	if pageID == "" {
		return true, nil
	}
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pages p JOIN page_access a ON a.page_id = p.id
		WHERE p.id = ? AND p.deleted_at IS NULL AND a.user_id = ?)`, pageID, u.ID).Scan(&open)
	return open, err
}

func roomFor(ctx context.Context, tx *sql.Tx, u auth.User, now time.Time) error {
	var n int
	err := tx.QueryRowContext(ctx, `SELECT count(*) FROM team_events WHERE author_id = ? AND seen_to > ?`, u.ID, now.Unix()).Scan(&n)
	if err == nil && n >= MaxOwn {
		err = i18n.Wrap(pages.ErrInvalid, "bạn đã tạo {0} sự kiện chưa qua, hãy huỷ bớt", MaxOwn)
	}
	return err
}

func with(ids []int64, id int64) []int64 {
	out := append(slices.Clone(ids), id)
	slices.Sort(out)
	return slices.Compact(out)
}

func without(ids []int64, gone ...int64) []int64 {
	return slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return slices.Contains(gone, id) })
}

func setPeople(ctx context.Context, tx *sql.Tx, id string, people []int64, answers map[int64]string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM team_event_people WHERE event_id = ?`, id); err != nil {
		return err
	}
	for _, p := range people {
		if _, err := tx.ExecContext(ctx, `INSERT INTO team_event_people(event_id, user_id, answer) VALUES (?, ?, ?)`, id, p, answers[p]); err != nil {
			return err
		}
	}
	return nil
}

func answersOf(ctx context.Context, tx *sql.Tx, id string) (people []int64, answers map[int64]string, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT user_id, answer FROM team_event_people WHERE event_id = ? ORDER BY user_id`, id)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	answers = map[int64]string{}
	for rows.Next() {
		var p int64
		var answer string
		if err := rows.Scan(&p, &answer); err != nil {
			return nil, nil, err
		}
		people, answers[p] = append(people, p), answer
	}
	return people, answers, rows.Err()
}

func (e *Event) dueAfter(after, now time.Time) sql.NullInt64 {
	if e.Remind == 0 {
		return sql.NullInt64{}
	}
	due, ok := e.rule.nextDue(after, now, time.Duration(e.Remind)*time.Minute)
	return sql.NullInt64{Int64: due.Unix(), Valid: ok}
}

func (e *Event) pending(now time.Time) time.Time {
	if e.remindAt != 0 && e.remindAt <= now.Unix() {
		return time.Unix(e.remindAt-1, 0)
	}
	return now
}

func (s *Service) insert(ctx context.Context, tx *sql.Tx, e *Event, after, now time.Time) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_events(id, title, zone, start_at, end_at, last_day, seen_from, seen_to, updated_at, version, author_id)
		VALUES (?, '', '', 0, 0, '', 0, 0, 0, 0, NULLIF(?, 0))`, e.ID, e.authorID); err != nil {
		return err
	}
	return s.save(ctx, tx, e, after, now)
}

func (s *Service) save(ctx context.Context, tx *sql.Tx, e *Event, after, now time.Time) error {
	r := e.rule
	from, to := r.bounds()
	_, err := tx.ExecContext(ctx, `UPDATE team_events SET workspace_id = NULLIF(?, 0), private = ?, title = ?, place = ?, note = ?, page_id = NULLIF(?, ''),
			all_day = ?, zone = ?, start_at = ?, end_at = ?, clock = ?, close = ?, repeat = ?, weekdays = ?, month_day = ?, until_day = ?, times = ?, last_day = ?,
			seen_from = ?, seen_to = ?, remind = ?, remind_at = ?, updated_at = ?, version = version + 1
		WHERE id = ?`, e.WorkspaceID, e.Private, e.Title, e.Place, e.Note, e.PageID,
		e.AllDay, e.Zone, r.origin.Unix(), r.origin.Add(r.length).Unix(), int64(r.clock/time.Second), int64(r.close/time.Second), r.every, r.weekdays, r.monthDay, e.Repeat.Until, e.Repeat.Times, r.last.Format(time.DateOnly),
		from.Unix(), to.Unix(), e.Remind, e.dueAfter(after, now), now.Unix(), e.ID)
	return err
}

func (s *Service) tell(ctx context.Context, tx *sql.Tx, u auth.User, e Event, what string, people []int64) ([]notify.Note, error) {
	next, ok := e.rule.upcoming(s.d.Now())
	if !ok {
		return nil, nil
	}
	return s.tellOf(ctx, tx, u, e, e.ref(what, next, e.rule.every != ""), people)
}

func (s *Service) tellOf(ctx context.Context, tx *sql.Tx, u auth.User, e Event, ref notify.EventRef, people []int64) ([]notify.Note, error) {
	people, err := s.Eligible(ctx, tx, e.WorkspaceID, people)
	if err != nil || len(people) == 0 {
		return nil, err
	}
	notes, err := notify.EventNotes(ref, u.ID, people)
	if err != nil {
		return nil, err
	}
	if err := s.d.Notify.DropOutdated(ctx, tx, ref, people); err != nil {
		return nil, err
	}
	return s.d.Notify.InsertTx(ctx, tx, notes)
}

func (e Event) ref(what string, at slot, repeats bool) notify.EventRef {
	if what == notify.EventCancelled {
		at.day, _ = at.civil(e.rule.loc)
	}
	return notify.EventRef{What: what, ID: e.ID, Day: at.day, Workspace: e.WorkspaceID, Title: e.Title, Start: at.start.Unix(), AllDay: e.AllDay, Zone: e.Zone, Repeats: repeats}
}

func (s *Service) auditor(u auth.User, before, after *Event, stays bool) func(context.Context) {
	action, e := "event_edit", after
	wasOpen, isOpen := before != nil && !before.Private, after != nil && !after.Private
	switch {
	case !wasOpen && !isOpen:
		return nil
	case !wasOpen:
		action = "event_add"
	case !isOpen && stays:
		e = before
	case !isOpen:
		action, e = "event_delete", before
	}
	details := map[string]any{"id": e.ID}
	if e.WorkspaceID != 0 {
		details["workspace"] = e.WorkspaceID
	} else {
		details["name"] = e.Title
	}
	return func(ctx context.Context) { s.d.Audit(ctx, u.ID, action, "", details) }
}

func (s *Service) own(ctx context.Context, tx *sql.Tx, u auth.User, id, day, scope string, version *int64) (e Event, d time.Time, err error) {
	list, err := s.load(ctx, tx, u, ` AND e.id = ?3`, id)
	switch {
	case err != nil:
		return e, d, err
	case len(list) == 0:
		return e, d, pages.ErrNotFound
	case !list[0].CanEdit:
		return e, d, pages.ErrForbidden
	case version != nil && *version != list[0].Version:
		return e, d, ErrStale
	}
	e = list[0]
	repeats := e.rule.every != ""
	if repeats && (scope != One && scope != Following || day == "") {
		return e, d, i18n.Wrap(pages.ErrInvalid, "sự kiện này lặp lại: hãy cho biết ngày nào, và chỉ lần này (one) hay tất cả từ đây (following)")
	}
	if day == "" {
		return e, e.rule.first, nil
	}
	if e, ok := e.on(day, s.d.Now()); ok {
		return e, parseDay(day), nil
	}
	return e, d, pages.ErrNotFound
}

// Update changes one occurrence, or the event from an occurrence on. "From here on" ends the old series the day before
// and starts a new one, whose event is returned; from the first day it changes the event itself.
func (s *Service) Update(ctx context.Context, u auth.User, id string, c Change) (Event, error) {
	e, err := s.inTx(ctx, func(tx *sql.Tx) (outcome, error) {
		e, d, err := s.own(ctx, tx, u, id, c.Day, c.Scope, c.Version)
		switch {
		case err != nil:
			return outcome{}, err
		case e.rule.every != "" && c.Scope == One:
			return s.move(ctx, tx, u, e, d, c)
		}
		return s.changeFrom(ctx, tx, u, e, d, c)
	})
	if err != nil {
		return Event{}, err
	}
	got, err := s.Get(ctx, u, e.ID, e.Day)
	if errors.Is(err, pages.ErrNotFound) {
		one := []Event{e}
		err = s.titles(ctx, u, one)
		return one[0], err
	}
	return got, err
}

func (s *Service) move(ctx context.Context, tx *sql.Tx, u auth.User, e Event, d time.Time, c Change) (outcome, error) {
	if c.beyondTimes() {
		return outcome{}, i18n.Wrap(pages.ErrInvalid, "với một lần của sự kiện lặp lại, chỉ đổi được giờ bắt đầu và kết thúc")
	}
	before, _ := e.rule.slot(d)
	from, to, err := newTimes(before.start.In(e.rule.loc), before.end.In(e.rule.loc), e.AllDay, e.rule.loc, c)
	if err != nil {
		return outcome{}, err
	}
	start, end, err := parseSpan(from, to, e.AllDay, e.rule.loc)
	if err != nil {
		return outcome{}, err
	}
	e = e.at(before, e.rule.loc)
	if start.Equal(before.start) && end.Equal(before.end) {
		return outcome{event: e}, nil
	}
	e.rule.changes[before.day] = change{start: start.UTC(), end: end.UTC()}
	if _, err := tx.ExecContext(ctx, `INSERT INTO team_event_changes(event_id, day, start_at, end_at) VALUES (?, ?, ?, ?)
		ON CONFLICT DO UPDATE SET start_at = excluded.start_at, end_at = excluded.end_at`, e.ID, before.day, start.Unix(), end.Unix()); err != nil {
		return outcome{}, err
	}
	now := s.d.Now()
	if err := s.save(ctx, tx, &e, e.pending(now), now); err != nil {
		return outcome{}, err
	}
	after, _ := e.rule.slot(d)
	var notes []notify.Note
	if e.ends(before).After(now) || e.ends(after).After(now) {
		people, _, err := answersOf(ctx, tx, e.ID)
		if err != nil {
			return outcome{}, err
		}
		if notes, err = s.tellOf(ctx, tx, u, e, e.ref(notify.EventMoved, after, false), without(people, u.ID)); err != nil {
			return outcome{}, err
		}
	}
	return outcome{event: e, was: e.ID, changes: notes, audit: s.auditor(u, &e, &e, true)}, nil
}

func (e Event) ends(s slot) time.Time {
	_, end := s.instants(e.rule.loc)
	return end
}

func newTimes(start, end time.Time, allDay bool, loc *time.Location, c Change) (from, to string, err error) {
	last := end
	if allDay {
		start, last = start.UTC(), end.UTC().AddDate(0, 0, -1)
	}
	from, to = formatAt(start, allDay), formatAt(last, allDay)
	if c.Start != nil {
		from = *c.Start
		at, err := parseAt(from, allDay, loc)
		if err != nil {
			return "", "", err
		}
		to = formatAt(at.Add(last.Sub(start)), allDay)
	}
	if c.End != nil {
		to = *c.End
	}
	return from, to, nil
}

func set[T any](to, from *T) {
	if from != nil {
		*to = *from
	}
}

func (s *Service) input(e Event, d time.Time, c Change) (in Input, monthDay int, err error) {
	at := e.at(e.rule.planned(d), e.rule.loc)
	in = Input{Title: e.Title, AllDay: e.AllDay, Zone: e.Zone, Place: e.Place, Note: e.Note, Workspace: e.WorkspaceID, Private: e.Private, Page: e.PageID, Repeat: e.Repeat, Remind: e.Remind}
	set(&in.Title, c.Title)
	set(&in.AllDay, c.AllDay)
	set(&in.Zone, c.Zone)
	set(&in.Place, c.Place)
	set(&in.Note, c.Note)
	set(&in.Workspace, c.Workspace)
	set(&in.Private, c.Private)
	set(&in.Page, c.Page)
	set(&in.Remind, c.Remind)
	loc, ok := Zone(in.Zone)
	if !ok {
		return in, 0, badZone()
	}
	if in.AllDay != e.AllDay {
		if c.Start == nil || c.End == nil {
			return in, 0, i18n.Wrap(pages.ErrInvalid, "khi đổi giữa cả ngày và theo giờ, hãy cho biết cả lúc bắt đầu và kết thúc")
		}
		in.Start, in.End = *c.Start, *c.End
	} else if in.Start, in.End, err = newTimes(at.Start.In(loc), at.End.In(loc), in.AllDay, loc, c); err != nil {
		return in, 0, err
	}
	start, err := parseAt(in.Start, in.AllDay, loc)
	if err != nil {
		return in, 0, err
	}
	first := civilDay(start)
	if first.Equal(d) {
		monthDay = e.rule.monthDay
	}
	if c.Repeat != nil {
		in.Repeat = *c.Repeat
		return in, monthDay, nil
	}
	if in.Repeat.Times > 0 {
		in.Repeat.Times = at.Remaining()
	}
	if mask := e.rule.weekdays; mask != 0 && mask&(1<<first.Weekday()) == 0 {
		in.Repeat.On = weekdayNames(shiftWeek(mask, int(first.Weekday()-d.Weekday()+7)%7))
	}
	return in, monthDay, nil
}

func shiftWeek(mask, by int) int { return (mask<<by | mask>>(7-by)) & 0x7f }

func (r *rule) follow(old *rule, d time.Time) (sameTimes, sameDays bool) {
	was, is := old.planned(d), r.planned(r.first)
	if old.allDay != r.allDay || old.loc.String() != r.loc.String() {
		return false, false
	}
	sameStart, sameEnd := was.start.Equal(is.start), was.end.Equal(is.end)
	if sameStart {
		r.clock = old.clock
	}
	if sameEnd && r.first.Equal(d) {
		r.close = old.close
	}
	return sameStart && sameEnd, old.every == r.every && old.weekdays == r.weekdays && old.monthDay == r.monthDay
}

func (r *rule) changesFrom(d time.Time) map[string]change {
	out := map[string]change{}
	for day, c := range r.changes {
		if day >= d.Format(time.DateOnly) {
			out[day] = c
		}
	}
	return out
}

func (r *rule) ahead(changes map[string]change, now time.Time) bool {
	for day, c := range changes {
		if _, end := r.planned(parseDay(day)).instants(r.loc); end.After(now) || c.end.After(now) {
			return true
		}
	}
	return false
}

func (s *Service) changeFrom(ctx context.Context, tx *sql.Tx, u auth.User, e Event, d time.Time, c Change) (outcome, error) {
	in, monthDay, err := s.input(e, d, c)
	if err != nil {
		return outcome{}, err
	}
	next, err := build(in, monthDay)
	if err != nil {
		return outcome{}, err
	}
	listed, answers, err := answersOf(ctx, tx, e.ID)
	if err != nil {
		return outcome{}, err
	}
	people, err := s.Eligible(ctx, tx, e.WorkspaceID, listed)
	if err != nil {
		return outcome{}, err
	}
	if err := s.allowed(ctx, tx, u, e, c); err != nil {
		return outcome{}, err
	}
	invited := people
	if c.People != nil {
		invited = *c.People
		if _, takesPart := answers[e.authorID]; takesPart {
			if found, err := s.Eligible(ctx, tx, in.Workspace, []int64{e.authorID}); err != nil {
				return outcome{}, err
			} else if len(found) > 0 {
				invited = with(invited, e.authorID)
			}
		}
		invited = slices.Compact(slices.Sorted(slices.Values(invited)))
	}
	if c.People != nil || in.Workspace != e.WorkspaceID {
		if err := s.invitable(ctx, tx, in.Workspace, invited); err != nil {
			return outcome{}, err
		}
	}
	now, special := s.d.Now(), e.rule.changesFrom(d)
	sameTimes, sameDays := next.rule.follow(e.rule, d)
	changed := !sameTimes || !sameDays || e.Place != next.Place
	if changed {
		answers = map[int64]string{u.ID: answers[u.ID]}
	}
	if sameTimes && sameDays && next.rule.last.Equal(e.rule.last) {
		next.rule.changes = special
	} else {
		changed = changed || e.rule.ahead(special, now)
		if _, err := tx.ExecContext(ctx, `DELETE FROM team_event_changes WHERE event_id = ? AND day >= ?`, e.ID, d.Format(time.DateOnly)); err != nil {
			return outcome{}, err
		}
	}
	next.ID, next.authorID, next.Day = e.ID, e.authorID, next.rule.first.Format(time.DateOnly)
	stays := false
	if d.Equal(e.rule.first) {
		err = s.save(ctx, tx, &next, e.pending(now), now)
	} else {
		if u.ID == e.authorID {
			if err := roomFor(ctx, tx, u, now); err != nil {
				return outcome{}, err
			}
		}
		next.ID = rand.Text()
		if err = s.insert(ctx, tx, &next, e.pending(now), now); err == nil {
			stays, err = s.split(ctx, tx, e, next.ID, d, now)
		}
	}
	if err != nil {
		return outcome{}, err
	}
	if err := setPeople(ctx, tx, next.ID, invited, answers); err != nil {
		return outcome{}, err
	}
	notes, err := s.tell(ctx, tx, u, next, notify.EventAsked, without(invited, with(people, u.ID)...))
	if err != nil {
		return outcome{}, err
	}
	var changes []notify.Note
	if changed {
		changes, err = s.tell(ctx, tx, u, next, notify.EventChanged, without(invited, with(without(invited, people...), u.ID)...))
		if err != nil {
			return outcome{}, err
		}
	}
	return outcome{event: next, notes: notes, was: e.ID, changes: changes, audit: s.auditor(u, &e, &next, stays)}, nil
}

func (s *Service) allowed(ctx context.Context, tx *sql.Tx, u auth.User, e Event, c Change) error {
	if c.Workspace != nil && *c.Workspace != e.WorkspaceID {
		if err := s.inWorkspace(ctx, tx, u, *c.Workspace); err != nil {
			return err
		}
	}
	if c.Page == nil || *c.Page == e.PageID && e.PageID == "" {
		return nil
	}
	open, err := opens(ctx, tx, u, e.PageID)
	if err != nil {
		return err
	}
	if !open && *c.Page == "" {
		return i18n.Wrap(pages.ErrInvalid, "sự kiện này dẫn tới một trang bạn không mở được, nên liên kết được giữ lại")
	}
	return canOpen(ctx, tx, u, *c.Page)
}

func (s *Service) split(ctx context.Context, tx *sql.Tx, e Event, next string, d, now time.Time) (stays bool, err error) {
	if _, err := tx.ExecContext(ctx, `UPDATE team_event_changes SET event_id = ? WHERE event_id = ? AND day >= ?`, next, e.ID, d.Format(time.DateOnly)); err != nil {
		return false, err
	}
	if err := s.endBefore(ctx, tx, e, d, now); err != nil {
		return false, err
	}
	return stored(ctx, tx, e.ID)
}

func stored(ctx context.Context, tx *sql.Tx, id string) (found bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM team_events WHERE id = ?)`, id).Scan(&found)
	return found, err
}

func (s *Service) endBefore(ctx context.Context, tx *sql.Tx, e Event, d, now time.Time) error {
	old := *e.rule
	old.changes = map[string]change{}
	for day, c := range e.rule.changes {
		if day < d.Format(time.DateOnly) {
			old.changes[day] = c
		}
	}
	for old.last = d.AddDate(0, 0, -1); old.last.After(old.first) && !old.occursOn(old.last); {
		old.last = old.last.AddDate(0, 0, -1)
	}
	e.rule, e.Repeat.Until, e.Repeat.Times = &old, d.AddDate(0, 0, -1).Format(time.DateOnly), 0
	if _, err := tx.ExecContext(ctx, `DELETE FROM team_event_changes WHERE event_id = ? AND day >= ?`, e.ID, d.Format(time.DateOnly)); err != nil {
		return err
	}
	return s.saveOrDrop(ctx, tx, e, now)
}

func (s *Service) saveOrDrop(ctx context.Context, tx *sql.Tx, e Event, now time.Time) error {
	if _, any := e.on("", now); any {
		return s.save(ctx, tx, &e, e.pending(now), now)
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM team_events WHERE id = ?`, e.ID)
	return err
}

// Cancel removes one occurrence, or the event from an occurrence on.
func (s *Service) Cancel(ctx context.Context, u auth.User, id, day, scope string, version *int64) error {
	_, err := s.inTx(ctx, func(tx *sql.Tx) (outcome, error) {
		e, d, err := s.own(ctx, tx, u, id, day, scope, version)
		if err != nil {
			return outcome{}, err
		}
		people, _, err := answersOf(ctx, tx, e.ID)
		if err != nil {
			return outcome{}, err
		}
		now, repeats := s.d.Now(), e.rule.every != "" && scope == Following
		gone, ahead := e.rule.slot(d)
		if repeats {
			tail := *e.rule
			tail.first, tail.origin = d, time.Time{}
			gone, ahead = tail.upcoming(now)
		} else {
			ahead = ahead && e.ends(gone).After(now)
		}
		switch {
		case e.rule.every != "" && scope == One:
			e.rule.changes[day] = change{cancelled: true}
			if _, err = tx.ExecContext(ctx, `INSERT INTO team_event_changes(event_id, day) VALUES (?, ?)
				ON CONFLICT DO UPDATE SET start_at = NULL, end_at = NULL`, e.ID, day); err == nil {
				err = s.saveOrDrop(ctx, tx, e, now)
			}
		case d.Equal(e.rule.first):
			_, err = tx.ExecContext(ctx, `DELETE FROM team_events WHERE id = ?`, e.ID)
		default:
			err = s.endBefore(ctx, tx, e, d, now)
		}
		if err != nil {
			return outcome{}, err
		}
		stays, err := stored(ctx, tx, e.ID)
		if err != nil {
			return outcome{}, err
		}
		var notes []notify.Note
		if ahead {
			ref := e.ref(notify.EventCancelled, gone, repeats)
			ref.Gone = !stays
			if notes, err = s.tellOf(ctx, tx, u, e, ref, without(people, u.ID)); err != nil {
				return outcome{}, err
			}
		}
		return outcome{event: e, notes: notes, audit: s.auditor(u, &e, nil, stays)}, nil
	})
	return err
}

// Answer stores whether u comes. It holds for every day of a repeating event.
func (s *Service) Answer(ctx context.Context, u auth.User, id, answer string) error {
	list, err := s.load(ctx, s.d.DB, u, ` AND e.id = ?3`, id)
	switch {
	case err != nil:
		return err
	case len(list) == 0:
		return pages.ErrNotFound
	case !list[0].Invited:
		return pages.ErrForbidden
	case !slices.Contains([]string{Yes, No, Maybe}, answer):
		return i18n.Wrap(pages.ErrInvalid, "câu trả lời phải là yes, no hoặc maybe")
	}
	_, err = s.d.DB.ExecContext(ctx, `UPDATE team_event_people SET answer = ? WHERE event_id = ? AND user_id = ?`, answer, id, u.ID)
	return err
}
