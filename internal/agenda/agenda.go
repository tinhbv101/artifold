// Package agenda gathers what waits for a person and what has a day, over the pages they can open now.
package agenda

import (
	"cmp"
	"context"
	"database/sql"
	"slices"
	"strconv"
	"strings"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
	"teampages/internal/paths"
	"teampages/internal/teamevents"
	"teampages/internal/timeoff"
)

// Kinds of entries.
const (
	KindCard      = "card"
	KindTask      = "doc_task"
	KindRow       = "row"
	KindReview    = "review"
	KindApproval  = "approval"
	KindRead      = "read"
	KindReviewDay = "review_day"
	KindReminder  = "reminder"
	KindEvent     = "event"
	KindAway      = "away"
	KindPath      = "path"
)

// Groups of My work, by day.
const (
	GroupOverdue = "overdue"
	GroupToday   = "today"
	GroupWeek    = "week"
	GroupLater   = "later"
	GroupNone    = "none"
)

const (
	// MaxPages is how many pages one list takes entries from, those changed last first; documents with own tasks come on top.
	MaxPages = 100
	// MaxEntries is the most entries of one list.
	MaxEntries = 2000
	// MaxRead is how many boards and databases one list looks into, those without an entry included.
	MaxRead     = 1000
	maxZoneName = 64
)

var (
	// MineKinds are the kinds of My work and RangeKinds those of the calendar, in display order.
	MineKinds  = []string{KindCard, KindTask, KindReview, KindApproval, KindRead, KindReviewDay, KindReminder, KindEvent, KindPath}
	RangeKinds = []string{KindEvent, KindCard, KindRow, KindTask, KindReviewDay, KindReminder, KindAway}
	// Groups are the groups of My work in display order.
	Groups = []string{GroupOverdue, GroupToday, GroupWeek, GroupLater, GroupNone}

	kindOrder   = []string{KindEvent, KindCard, KindTask, KindRow, KindReview, KindApproval, KindRead, KindReviewDay, KindReminder, KindAway, KindPath}
	sourceKinds = map[string]string{"tasks": KindCard, "db": KindRow, "doc": KindTask}
)

type Deps struct {
	DB     *sql.DB
	Pages  *pages.Service
	Live   *live.Server
	Tasks  *doc.TaskIndex
	Notify *notify.Store
	// Forms may be nil: then nothing waits for approval.
	Forms *form.Service
	// Events may be nil: then there are no team events.
	Events *teamevents.Service
	// TimeOff may be nil: then nobody is shown as away.
	TimeOff *timeoff.Service
	// Paths may be nil: then there are no reading paths.
	Paths *paths.Service
	Now   func() time.Time
}

type Service struct{ d Deps }

func New(d Deps) *Service { return &Service{d} }

// Entry is one thing that waits for a person or has a day. Day is YYYY-MM-DD or empty; only a reminder and an event at a time have an instant, At.
// An event has Event, and lasts from Day to Event.ToDay. Detail is the date property of a row, or who asks. A reminder with Lost is about a page that can no longer be opened.
type Entry struct {
	Kind, Page, PageTitle string
	ID, Title, Detail     string
	Day, Path             string
	At                    time.Time
	Note, Ref             string
	Mine, Done, CanTick   bool
	Lost                  bool
	Event                 *teamevents.Event
	// Away lasts from Day to Away.To; for a holiday of the team its UserID is 0.
	Away *timeoff.Entry
	// Reading is a reading path with steps left; its Detail is how many are done.
	Reading *paths.Path
}

// PageRef is a page a list can be narrowed to.
type PageRef struct{ ID, Title string }

// List holds entries by day, those without one last. Partial says that some pages were left out.
type List struct {
	Today, Zone string
	Entries     []Entry
	Partial     bool
	Pages       []PageRef
}

// Range picks what the calendar shows between two days, both included; Page, Kind and Mine narrow it.
type Range struct {
	From, To   string
	Page, Kind string
	Mine       bool
	Zone       *time.Location
}

// Zone finds a time zone by its IANA name; ok is false for an empty or unknown one.
func Zone(name string) (loc *time.Location, ok bool) {
	if name == "" || name == "Local" || len(name) > maxZoneName {
		return nil, false
	}
	loc, err := time.LoadLocation(name)
	return loc, err == nil
}

func zoneName(now time.Time) string {
	if now.Location() == time.Local {
		return now.Format("UTC-07:00")
	}
	return now.Location().String()
}

// Today is the current day in zone.
func (s *Service) Today(zone *time.Location) string {
	return s.d.Now().In(zone).Format(time.DateOnly)
}

// ServerZone is the zone used for a person whose own is unknown.
func (s *Service) ServerZone() *time.Location { return s.d.Now().Location() }

// Group places the entry relative to today; weeks end on Sunday.
func (e Entry) Group(today string) string {
	switch {
	case e.Day == "":
		return GroupNone
	case e.Day < today:
		return GroupOverdue
	case e.Day == today:
		return GroupToday
	case e.Day <= Sunday(today):
		return GroupWeek
	}
	return GroupLater
}

// Sunday is the last day of the week that day is in.
func Sunday(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return ""
	}
	return t.AddDate(0, 0, (7-int(t.Weekday()))%7).Format(time.DateOnly)
}

func isDay(s string) bool {
	_, err := time.Parse(time.DateOnly, s)
	return err == nil
}

// Mine lists what waits for u: open cards and document tasks given to them, requests they have to decide, pages to
// confirm, review days they are in charge of and their reminders. An empty kind means all.
func (s *Service) Mine(ctx context.Context, u auth.User, kind string, zone *time.Location) (List, error) {
	return s.waiting(ctx, u, kind, zone, false)
}

func (s *Service) waiting(ctx context.Context, u auth.User, kind string, zone *time.Location, byKey bool) (List, error) {
	if kind != "" && !slices.Contains(MineKinds, kind) || byKey && kind == KindRead {
		return List{}, i18n.Wrap(pages.ErrInvalid, "loại việc không hợp lệ")
	}
	c := collector{s: s, u: u, kind: kind, zone: zone, waiting: true, own: true}
	parts := []func(context.Context) error{c.requests, c.reviewDays, c.reminders, c.events, c.readingPaths}
	if !byKey {
		parts = append(parts, c.reads)
	}
	return c.run(ctx, parts...)
}

// Range lists what has a day in q, on the pages u can open now; a page they cannot open gives pages.ErrNotFound.
func (s *Service) Range(ctx context.Context, u auth.User, q Range) (List, error) {
	if q.Kind != "" && !slices.Contains(RangeKinds, q.Kind) || !isDay(q.From) || !isDay(q.To) {
		return List{}, i18n.Wrap(pages.ErrInvalid, "bộ lọc lịch không hợp lệ")
	}
	c := collector{s: s, u: u, kind: q.Kind, zone: q.Zone, page: q.Page, from: q.From, to: q.To, own: q.Mine}
	if q.Page != "" {
		p, err := s.d.Pages.Access(ctx, u.ID, q.Page)
		if err != nil {
			return List{}, err
		}
		c.offer(PageRef{p.ID, p.Title})
	}
	list, err := c.run(ctx, c.reviewDays, c.reminders, c.events)
	if err != nil {
		return List{}, err
	}
	return s.withAway(ctx, u, q, list)
}

type collector struct {
	s          *Service
	u          auth.User
	kind, page string
	from, to   string
	own        bool
	waiting    bool
	zone       *time.Location
	list       List
}

func (c *collector) wants(kind string) bool { return c.kind == "" || c.kind == kind }

func (c *collector) add(e Entry) { c.list.Entries = append(c.list.Entries, e) }

func (c *collector) offer(p PageRef) {
	if !slices.ContainsFunc(c.list.Pages, func(q PageRef) bool { return q.ID == p.ID }) {
		c.list.Pages = append(c.list.Pages, p)
	}
}

func (c *collector) run(ctx context.Context, parts ...func(context.Context) error) (List, error) {
	c.list.Today, c.list.Zone = c.s.Today(c.zone), zoneName(c.s.d.Now().In(c.zone))
	for _, part := range append(parts, c.content) {
		if err := part(ctx); err != nil {
			return List{}, err
		}
	}
	if c.own {
		slices.SortStableFunc(c.list.Entries, byDay)
	}
	var events []Entry
	if c.waiting {
		var rest []Entry
		for _, e := range c.list.Entries {
			if e.Kind == KindEvent || e.Kind == KindPath {
				events = append(events, e)
			} else {
				rest = append(rest, e)
			}
		}
		c.list.Entries = rest
	}
	if len(c.list.Entries) > MaxEntries {
		c.list.Entries, c.list.Partial = c.list.Entries[:MaxEntries], true
	}
	c.list.Entries = append(c.list.Entries, events...)
	for _, e := range c.list.Entries {
		if e.Page != "" {
			c.offer(PageRef{e.Page, e.PageTitle})
		}
	}
	slices.SortFunc(c.list.Pages, func(a, b PageRef) int { return cmp.Or(strings.Compare(a.Title, b.Title), strings.Compare(a.ID, b.ID)) })
	slices.SortStableFunc(c.list.Entries, byDay)
	return c.list, nil
}

func byDay(a, b Entry) int {
	if (a.Day == "") != (b.Day == "") {
		return strings.Compare(b.Day, a.Day)
	}
	return cmp.Or(strings.Compare(a.Day, b.Day), a.At.Compare(b.At), cmp.Compare(slices.Index(kindOrder, a.Kind), slices.Index(kindOrder, b.Kind)),
		strings.Compare(a.Title, b.Title), strings.Compare(a.Page, b.Page), strings.Compare(a.ID, b.ID))
}

func (c *collector) requests(ctx context.Context) error {
	if c.wants(KindReview) {
		list, err := c.s.d.Pages.ToReview(ctx, c.u)
		if err != nil {
			return err
		}
		for _, r := range list {
			c.add(Entry{Kind: KindReview, Page: r.PageID, PageTitle: r.PageTitle, ID: strconv.Itoa(r.Round), Title: r.PageTitle, Detail: r.Requester, Mine: true, Path: "/a/" + r.PageID + "#review"})
		}
	}
	if !c.wants(KindApproval) || c.s.d.Forms == nil {
		return nil
	}
	list, err := c.s.d.Forms.Waiting(ctx, c.u)
	for _, r := range list {
		id := strconv.FormatInt(r.ID, 10)
		c.add(Entry{Kind: KindApproval, Page: r.FormID, PageTitle: r.Title, ID: id, Title: r.Title, Detail: r.Submitter, Mine: true, Path: "/approvals/" + id})
	}
	return err
}

func (c *collector) reads(ctx context.Context) error {
	if !c.wants(KindRead) {
		return nil
	}
	list, err := c.s.d.Pages.ToRead(ctx, c.u)
	for _, r := range list {
		c.add(Entry{Kind: KindRead, Page: r.PageID, PageTitle: r.PageTitle, ID: strconv.Itoa(r.Number), Title: r.PageTitle, Detail: r.Asker, Day: r.Due, Mine: true, Path: "/a/" + r.PageID + "#reads"})
	}
	return err
}

func (c *collector) reviewDays(ctx context.Context) error {
	if !c.wants(KindReviewDay) {
		return nil
	}
	list, err := c.s.d.Pages.ReviewDays(ctx, c.u, pages.ReviewDayQuery{Page: c.page, From: c.from, To: c.to, Mine: c.own})
	for _, r := range list {
		c.add(Entry{Kind: KindReviewDay, Page: r.PageID, PageTitle: r.PageTitle, Title: r.PageTitle, Day: r.Day, Mine: r.Mine, Path: "/a/" + r.PageID + "#freshness"})
	}
	return err
}

func (c *collector) reminders(ctx context.Context) error {
	if !c.wants(KindReminder) {
		return nil
	}
	list, err := c.s.d.Notify.Reminders(ctx, c.s.d.Pages, c.u.ID)
	for _, r := range list {
		e := Entry{Kind: KindReminder, Page: r.PageID, PageTitle: r.PageTitle, ID: strconv.FormatInt(r.ID, 10), Title: cmp.Or(r.Note, r.PageTitle),
			Day: r.At.In(c.zone).Format(time.DateOnly), At: r.At, Note: r.Note, Ref: r.Ref, Lost: r.Lost, Mine: true}
		if !r.Lost {
			e.Path = notify.CommentPath(r.PageID, r.Ref)
		}
		if (c.page == "" || c.page == r.PageID) && (c.waiting || e.Day >= c.from && e.Day <= c.to) {
			c.add(e)
		}
	}
	return err
}

func (c *collector) events(ctx context.Context) error {
	if !c.wants(KindEvent) || c.s.d.Events == nil {
		return nil
	}
	today := c.s.Today(c.zone)
	q := teamevents.Query{From: c.from, To: c.to, Zone: c.zone, Page: c.page, Mine: c.own}
	if c.waiting {
		q.From, q.To = today, Sunday(today)
	}
	list, more, err := c.s.d.Events.List(ctx, c.u, q)
	for _, ev := range list {
		e := Entry{Kind: KindEvent, Page: ev.PageID, PageTitle: ev.PageTitle, ID: ev.ID, Title: ev.Title, Detail: ev.Place, Day: ev.FromDay, Path: ev.Path(), Mine: ev.Invited, Event: &ev}
		if !ev.AllDay {
			e.At = ev.Start
		}
		if c.waiting {
			if ev.Over(c.s.d.Now()) {
				continue
			}
			e.Day = max(e.Day, today)
		}
		c.add(e)
	}
	c.list.Partial = c.list.Partial || more
	return err
}

type source struct {
	id, title, kind string
	edits, locked   bool
}

const (
	canOpen = `EXISTS (SELECT 1 FROM pages p JOIN page_access a ON a.page_id = p.id WHERE p.id = ?1 AND p.deleted_at IS NULL AND a.user_id = ?2)`

	sourcesQuery = `SELECT p.id, p.title, p.live_kind, acc.rank >= 2, p.locked_at IS NOT NULL
		FROM pages p JOIN live_stores s ON s.page_id = p.id AND s.kind = p.live_kind
		JOIN (SELECT page_id, max(rank) AS rank FROM page_access WHERE user_id = ?1 GROUP BY page_id) acc ON acc.page_id = p.id
		WHERE p.deleted_at IS NULL AND (p.live_kind = 'tasks' OR p.live_kind = 'db' AND ?2
			OR p.live_kind = 'doc' AND p.id IN (SELECT page_id FROM doc_tasks WHERE gone_at = 0))
		ORDER BY max(p.updated_at, COALESCE((SELECT r.updated_at FROM live_records r WHERE r.page_id = p.id ORDER BY r.seq DESC LIMIT 1), 0)) DESC, p.id`

	mineCards = `SELECT r.coll, r.id, r.data FROM live_records r WHERE r.page_id = ?1 AND r.deleted = 0 AND (r.coll = 'columns' OR r.coll = 'cards'
		AND EXISTS (SELECT 1 FROM json_each(CASE WHEN json_valid(r.data) THEN r.data END, '$.assignees') WHERE value = ?2)) AND ` + canOpen
	datedCards = `SELECT r.coll, r.id, r.data FROM live_records r WHERE r.page_id = ?1 AND r.deleted = 0 AND (r.coll = 'columns' OR r.coll = 'cards'
		AND CASE WHEN json_valid(r.data) THEN json_extract(r.data, '$.due') END BETWEEN ?3 AND ?4) AND ` + canOpen
	baseShape = `SELECT r.coll, r.id, r.data FROM live_records r WHERE r.page_id = ?1 AND r.deleted = 0 AND r.coll IN ('props', 'views') AND ` + canOpen
	datedRows = `SELECT r.coll, r.id, r.data FROM live_records r WHERE r.page_id = ?1 AND r.deleted = 0 AND r.coll = 'rows'
		AND CASE WHEN json_valid(r.data) THEN json_extract(r.data, ?5) END BETWEEN ?3 AND ?4 AND ` + canOpen + ` LIMIT 2001`
)

func (c *collector) sources(ctx context.Context) ([]source, error) {
	rows, err := c.s.d.DB.QueryContext(ctx, sourcesQuery, c.u.ID, !c.waiting)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []source
	for rows.Next() {
		var x source
		if err := rows.Scan(&x.id, &x.title, &x.kind, &x.edits, &x.locked); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (c *collector) docTasks(ctx context.Context) (map[string][]doc.Task, error) {
	out := map[string][]doc.Task{}
	if !c.wants(KindTask) {
		return out, nil
	}
	q := doc.TaskQuery{Viewer: c.u.ID, Page: c.page, From: c.from, To: c.to, Done: !c.waiting}
	if c.own {
		q.Who = c.u.ID
	}
	list, more, err := c.s.d.Tasks.List(ctx, q)
	c.list.Partial = c.list.Partial || more
	for _, t := range list {
		out[t.Page] = append(out[t.Page], t)
	}
	return out, err
}

func (c *collector) content(ctx context.Context) error {
	srcs, err := c.sources(ctx)
	if err != nil {
		return err
	}
	found, err := c.docTasks(ctx)
	if err != nil {
		return err
	}
	read := newReader(c.s.d.DB)
	defer read.close()
	for _, src := range srcs {
		c.offer(PageRef{src.id, src.title})
	}
	looked, gave, full := 0, 0, false
	for _, src := range srcs {
		if !c.wants(sourceKinds[src.kind]) || c.page != "" && src.id != c.page || src.kind == "doc" && len(found[src.id]) == 0 {
			continue
		}
		if src.kind == "doc" && c.own {
			c.lines(src, found[src.id])
			continue
		}
		if full || !c.own && len(c.list.Entries) > MaxEntries {
			continue
		}
		if src.kind != "doc" {
			looked++
		}
		before := len(c.list.Entries)
		if looked <= MaxRead {
			if err := c.read(ctx, read, src, found[src.id]); err != nil {
				return err
			}
		}
		if len(c.list.Entries) > before {
			gave++
		}
		if looked > MaxRead || gave > MaxPages {
			c.list.Entries, c.list.Partial, full = c.list.Entries[:before], true, true
		}
	}
	return nil
}

func (c *collector) read(ctx context.Context, read *reader, src source, found []doc.Task) error {
	switch src.kind {
	case "tasks":
		return c.cards(ctx, read, src)
	case "db":
		return c.rows(ctx, read, src)
	}
	c.lines(src, found)
	return nil
}

func (c *collector) lines(src source, list []doc.Task) {
	for _, t := range list {
		c.add(Entry{Kind: KindTask, Page: src.id, PageTitle: src.title, ID: t.Block, Title: t.Text, Day: t.Due, Done: t.Done, Mine: t.Who == c.u.ID,
			CanTick: !t.Done && src.edits && !src.locked, Path: "/a/" + src.id + "#block=" + t.Block})
	}
}

func (c *collector) cards(ctx context.Context, read *reader, src source) error {
	query, args := mineCards, []any{src.id, c.u.ID}
	if !c.waiting {
		query, args = datedCards, append(args, c.from, c.to)
	}
	recs, err := read.records(ctx, query, args...)
	if err != nil {
		return err
	}
	b := tasks.Load(recs)
	tick := src.edits && !src.locked && slices.ContainsFunc(b.Columns(), tasks.Column.IsDone)
	for _, col := range b.Columns() {
		done := col.IsDone()
		if done && c.waiting {
			continue
		}
		for _, k := range b.Cards(col.ID) {
			mine := slices.Contains(k.Assignees, c.u.ID)
			if c.own && !mine {
				continue
			}
			c.add(Entry{Kind: KindCard, Page: src.id, PageTitle: src.title, ID: k.ID, Title: k.Title, Day: k.Due, Done: done, Mine: mine,
				CanTick: tick && !done, Path: "/a/" + src.id + "#card=" + k.ID})
		}
	}
	return nil
}

func (c *collector) rows(ctx context.Context, read *reader, src source) error {
	recs, err := read.records(ctx, baseShape, src.id, c.u.ID)
	if err != nil {
		return err
	}
	shape := livedb.Load(recs)
	for _, p := range shape.CalendarProps() {
		recs, err := read.records(ctx, datedRows, src.id, c.u.ID, c.from, c.to, `$."`+p.ID+`"`)
		if err != nil {
			return err
		}
		c.list.Partial = c.list.Partial || len(recs) > MaxEntries
		for _, r := range livedb.Load(recs).Rows() {
			mine := shape.Names(r, c.u.ID)
			if day := r.Text(p.ID); isDay(day) && (mine || !c.own) {
				c.add(Entry{Kind: KindRow, Page: src.id, PageTitle: src.title, ID: r.ID, Title: r.Title, Detail: p.Name, Day: day, Mine: mine,
					Path: "/a/" + src.id + "#card=" + r.ID})
			}
		}
	}
	return nil
}
