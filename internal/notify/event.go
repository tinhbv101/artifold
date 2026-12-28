package notify

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"net/url"
	"slices"
	"time"

	"teampages/internal/i18n"
)

// KindEvent is a note about a team event. It has no page; its Ref holds an EventRef. Outside this app it goes out as an
// automation notice, which the installed phone apps know.
const KindEvent = "event"

// TimesPath is the app path of the questions about times.
const TimesPath = "/calendar/times"

// ReportsPath is the app path of the daily reports.
const ReportsPath = "/daily-reports"

// What an EventRef tells.
const (
	EventAsked     = "asked"
	EventChanged   = "changed"
	EventMoved     = "moved"
	EventCancelled = "cancelled"
	EventSoon      = "soon"
	EventOften     = "often"
	TimesAsked     = "times"
	TimesSoon      = "times_soon"
	TimesClosed    = "times_closed"
	TimesDecided   = "times_decided"
	ReportAsked    = "report"
)

// EventRef is what a KindEvent note says. Start and Zone give the time; Repeats means from that day on, Gone that a
// cancellation left nothing of the event. For TimesAsked and TimesSoon, ID is a question about times and Start its end; once
// it is over they are read as TimesClosed or TimesDecided, with the chosen start and the Event the reader may open.
// For ReportAsked, ID is a daily report, Day the day that was asked and Start its end.
type EventRef struct {
	What      string `json:"w"`
	ID        string `json:"e"`
	Day       string `json:"d"`
	Workspace int64  `json:"ws,omitempty"`
	Title     string `json:"t"`
	Start     int64  `json:"s"`
	AllDay    bool   `json:"a,omitempty"`
	Zone      string `json:"z"`
	Repeats   bool   `json:"r,omitempty"`
	Gone      bool   `json:"g,omitempty"`
	Event     string `json:"v,omitempty"`
	More      int    `json:"n,omitempty"`

	Others []string `json:"o,omitempty"`
}

// InsertTx is Insert inside the caller's transaction; the caller pushes the notes after the commit.
func (s *Store) InsertTx(ctx context.Context, tx *sql.Tx, n []Note) ([]Note, error) {
	return insertNotes(ctx, tx, n, s.now().Unix())
}

// DropOutdated removes the unread notes of users that a change or a move told by ref replaces.
func (s *Store) DropOutdated(ctx context.Context, tx *sql.Tx, ref EventRef, users []int64) error {
	if ref.What != EventChanged && ref.What != EventMoved {
		return nil
	}
	b, err := json.Marshal(users)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `DELETE FROM notifications WHERE user_id IN (SELECT value FROM json_each(?1)) AND kind = ?2 AND read_at IS NULL
		AND CASE WHEN kind = ?2 THEN ref ->> '$.e' = ?3 AND ref ->> '$.w' = ?4 AND (?4 = ?5 OR ref ->> '$.d' = ?6) END`,
		string(b), KindEvent, ref.ID, ref.What, EventChanged, ref.Day)
	return err
}

// EventNotes makes one note about ref for each of users.
func EventNotes(ref EventRef, actorID int64, users []int64) ([]Note, error) {
	words, err := json.Marshal(ref)
	if err != nil {
		return nil, err
	}
	out := make([]Note, len(users))
	for i, id := range users {
		out[i] = Note{UserID: id, ActorID: actorID, Kind: KindEvent, Ref: string(words)}
	}
	return out, nil
}

func eventRef(n Note) (r EventRef, ok bool) {
	return r, n.Kind == KindEvent && json.Unmarshal([]byte(n.Ref), &r) == nil
}

func (s *Store) openEvents(ctx context.Context, userID int64, notes []Note) (map[string]string, error) {
	ids, workspaces := map[string]bool{}, map[int64]bool{0: true}
	refs := map[string]EventRef{}
	for _, n := range notes {
		if r, ok := eventRef(n); ok {
			refs[n.Ref] = r
			ids[r.ID] = false
		}
	}
	if len(refs) == 0 {
		return nil, nil
	}
	var guest bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM guest_users WHERE user_id = ?)`, userID).Scan(&guest)
	if err != nil || guest {
		return nil, err
	}
	if err := s.eventState(ctx, userID, ids, workspaces); err != nil {
		return nil, err
	}
	out := map[string]string{}
	if err := s.openPaths(ctx, userID, refs, workspaces, out); err != nil {
		return nil, err
	}
	if err := s.openReports(ctx, userID, refs, out); err != nil {
		return nil, err
	}
	for key, r := range refs {
		if open, exists := ids[r.ID]; open || !exists && r.Gone && workspaces[r.Workspace] {
			out[key] = key
		}
	}
	return out, s.finishedTimes(ctx, userID, refs, out)
}

func (r EventRef) aboutTimes() bool { return r.What == TimesAsked || r.What == TimesSoon }

func (s *Store) finishedTimes(ctx context.Context, userID int64, refs map[string]EventRef, shown map[string]string) error {
	asked := map[string][]string{}
	for key := range shown {
		if r := refs[key]; r.aboutTimes() {
			asked[r.ID] = append(asked[r.ID], key)
		}
	}
	if len(asked) == 0 {
		return nil
	}
	b, err := json.Marshal(slices.Collect(maps.Keys(asked)))
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT c.id, CASE WHEN c.chosen > 0 AND json_valid(c.starts) THEN COALESCE(json_extract(c.starts, '$[' || (c.chosen - 1) || ']'), 0) ELSE 0 END, COALESCE(a.event_id, '')
		FROM time_choices c LEFT JOIN team_event_access a ON a.event_id = c.event_id AND a.user_id = ?1
		WHERE c.id IN (SELECT value FROM json_each(?2)) AND (c.closed_at IS NOT NULL OR c.closes_at <= ?3)`, userID, string(b), s.now().Unix())
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, event string
		var start int64
		if err := rows.Scan(&id, &start, &event); err != nil {
			return err
		}
		for _, key := range asked[id] {
			r := refs[key]
			if r.What = TimesClosed; start != 0 {
				r.What, r.Start, r.Event = TimesDecided, start, event
			}
			words, err := json.Marshal(r)
			if err != nil {
				return err
			}
			shown[key] = string(words)
		}
	}
	return rows.Err()
}

func (s *Store) eventState(ctx context.Context, userID int64, ids map[string]bool, workspaces map[int64]bool) error {
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	clear(ids)
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT e.id, 0, EXISTS (SELECT 1 FROM team_event_access a WHERE a.event_id = e.id AND a.user_id = ?1)
		FROM team_events e WHERE e.id IN (SELECT value FROM json_each(?2))
		UNION ALL SELECT choice_id, 0, 1 FROM time_choice_access WHERE user_id = ?1 AND choice_id IN (SELECT value FROM json_each(?2))
		UNION ALL SELECT '', workspace_id, 1 FROM workspace_users WHERE user_id = ?1`, userID, string(b))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var ws int64
		var open bool
		if err := rows.Scan(&id, &ws, &open); err != nil {
			return err
		}
		if id == "" {
			workspaces[ws] = true
		} else {
			ids[id] = open
		}
	}
	return rows.Err()
}

// EventOpen reports whether what a KindEvent note says still holds and its person may see it.
func (s *Store) EventOpen(ctx context.Context, n Note) (bool, error) {
	open, err := s.openEvents(ctx, n.UserID, []Note{n})
	if r, ok := eventRef(n); ok && r.aboutPath() {
		now, still := eventRef(Note{Kind: KindEvent, Ref: open[n.Ref]})
		return still && now.What != PathPast, err
	}
	return n.Kind == KindEvent && n.Ref != "" && open[n.Ref] == n.Ref, err
}

var eventTexts = map[string][2]string{
	PathGiven:      {"{0} giao cho bạn lộ trình đọc “{1}”. Người tạo và người phụ trách thấy bạn xong bước nào, kể cả bài đã đạt"},
	PathGivenDue:   {"{0} giao cho bạn lộ trình đọc “{1}”, nên xong trước hết ngày {2}. Người tạo và người phụ trách thấy bạn xong bước nào, kể cả bài đã đạt"},
	PathSoon:       {"Lộ trình đọc “{1}” của bạn còn bước chưa xong, hạn là {2}"},
	PathsAhead:     {"Lộ trình đọc “{1}” và {3} lộ trình khác của bạn còn bước chưa xong, hạn là {2}"},
	PathPast:       {"{0} đã giao cho bạn lộ trình đọc “{1}”, nay bạn không còn trong lộ trình đó"},
	ReportAsked:    {"Đến lúc trả lời “{1}”, sửa được tới {2}", "Đến lúc trả lời “{1}”, sửa được tới {2}"},
	EventAsked:     {"{0} mời bạn dự “{1}”, {2}", "{0} mời bạn dự “{1}”, lặp lại từ {2}"},
	EventChanged:   {"{0} đã đổi giờ hoặc nơi của “{1}”, nay là {2}", "{0} đã đổi giờ hoặc nơi của “{1}”, nay lặp lại từ {2}"},
	EventMoved:     {"{0} đã dời một lần của “{1}” sang {2}", "{0} đã dời một lần của “{1}” sang {2}"},
	EventCancelled: {"{0} đã huỷ “{1}”, {2}", "{0} đã huỷ “{1}” từ {2} trở đi"},
	EventSoon:      {"Nhắc sự kiện “{1}”, {2}", "Nhắc sự kiện “{1}”, {2}"},
	TimesAsked:     {"{0} hỏi bạn rảnh lúc nào cho “{1}”, hãy trả lời trước {2}", "{0} hỏi bạn rảnh lúc nào cho “{1}”, hãy trả lời trước {2}"},
	TimesSoon:      {"Bạn chưa cho biết giờ rảnh cho “{1}”, câu hỏi đóng lúc {2}", "Bạn chưa cho biết giờ rảnh cho “{1}”, câu hỏi đóng lúc {2}"},
	TimesClosed:    {"Câu hỏi giờ rảnh cho “{1}” đã đóng mà không chọn giờ", "Câu hỏi giờ rảnh cho “{1}” đã đóng mà không chọn giờ"},
	TimesDecided:   {"Đã chọn giờ cho “{1}”: {2}", "Đã chọn giờ cho “{1}”: {2}"},
	EventOften:     {"Sự kiện “{1}” đã thay đổi nhiều lần, hãy mở để xem giờ và nơi hiện tại", "Sự kiện “{1}” đã thay đổi nhiều lần, hãy mở để xem giờ và nơi hiện tại"},
}

// ChangedOften is a KindEvent note to push in place of n when no more pushes follow for a while: it names no time or place.
func ChangedOften(n Note) Note {
	r, ok := eventRef(n)
	if !ok {
		return n
	}
	r.What = EventOften
	if words, err := json.Marshal(r); err == nil {
		n.Ref = string(words)
	}
	return n
}

// EventText is what a KindEvent note says; "" for other kinds.
func EventText(lang string, n Note, actor string) string {
	r, ok := eventRef(n)
	texts, known := eventTexts[r.What]
	if !ok || !known {
		return ""
	}
	text := texts[0]
	if r.Repeats {
		text = texts[1]
	}
	return i18n.Phrase(lang, text, actor, r.Title, r.when(lang), r.More)
}

func (r EventRef) when(lang string) string {
	layout := map[string]string{i18n.VI: "02/01/2006", i18n.EN: "Jan 2, 2006"}[i18n.Normalize(lang)]
	at := time.Unix(r.Start, 0).UTC()
	if r.AllDay {
		return at.Format(layout)
	}
	loc, err := time.LoadLocation(r.Zone)
	if err != nil {
		return at.Format("15:04 "+layout) + " (UTC)"
	}
	return at.In(loc).Format("15:04 "+layout) + " (" + r.Zone + ")"
}

// EventPath is the app path a KindEvent note opens: the event, its day once it is cancelled, or the question about times.
func EventPath(n Note) string {
	r, _ := eventRef(n)
	if r.Event != "" {
		return "/calendar/events/" + url.PathEscape(r.Event)
	}
	if r.aboutTimes() || r.What == TimesClosed || r.What == TimesDecided {
		return TimesPath + "/" + url.PathEscape(r.ID)
	}
	switch {
	case r.What == PathPast:
		return ""
	case r.What == PathsAhead:
		return PathsPath
	case r.aboutPath():
		return ReadingPath(r.ID)
	}
	if r.What == ReportAsked {
		return r.reportPath()
	}
	if r.What == EventCancelled {
		return "/calendar?" + url.Values{"date": {r.Day}}.Encode()
	}
	return "/calendar/events/" + url.PathEscape(r.ID) + "?" + url.Values{"day": {r.Day}}.Encode()
}
