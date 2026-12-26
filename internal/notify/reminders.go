package notify

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// KindReminder is a note someone left for themselves; only that person ever sees it. Its Ref holds a reminderRef, which
// the feed turns into the plain ref and the Memo of an Item.
const KindReminder = "reminder"

const (
	// MaxReminders is how many open reminders one person may have.
	MaxReminders = 200
	// MaxReminderNote is the longest note of a reminder, in characters.
	MaxReminderNote  = 300
	maxReminderYears = 5
	fireAtOnce       = 200
)

// ErrNoReminder means that the person has no such open reminder: it was sent or deleted, or is someone else's.
var ErrNoReminder = errors.New("notify: no such reminder")

// Reminder is an open reminder of one person about a page. Ref names a comment on it as notes do: "c" and a page comment,
// "g" and a guest's comment, "t" and a live thread, "f" and an attachment; it is empty for the page itself and once the
// comment is gone. Lost means that the person cannot open the page now: PageID, PageTitle and Ref are empty then.
type Reminder struct {
	ID                           int64
	PageID, PageTitle, Ref, Note string
	At                           time.Time
	Lost                         bool
}

// CommentPath is the app path of what ref names on a page, or of the page itself.
func CommentPath(pageID, ref string) string {
	path := "/a/" + pageID
	switch {
	case strings.HasPrefix(ref, "t"):
		return path + "#thread=" + ref[1:]
	case strings.HasPrefix(ref, "c"), strings.HasPrefix(ref, "g"):
		return path + "#comments"
	case strings.HasPrefix(ref, "f"):
		return path + "/attachments/" + ref[1:]
	}
	return path
}

type reminderRef struct {
	Ref  string `json:"ref,omitempty"`
	Note string `json:"note,omitempty"`
}

func (s *Store) checkReminderTime(at time.Time) error {
	now := s.now()
	if !at.After(now) {
		return i18n.Wrap(pages.ErrInvalid, "giờ nhắc đã qua, hãy chọn giờ khác")
	}
	if at.After(now.AddDate(maxReminderYears, 0, 0)) {
		return i18n.Wrap(pages.ErrInvalid, "chỉ đặt lời nhắc trong vòng {0} năm tới", maxReminderYears)
	}
	return nil
}

func reminderNote(note string) (string, error) {
	note = strings.Join(strings.Fields(note), " ")
	if utf8.RuneCountInString(note) > MaxReminderNote {
		return "", i18n.Wrap(pages.ErrInvalid, "ghi chú dài tối đa {0} ký tự", MaxReminderNote)
	}
	return note, nil
}

// AddReminder reminds userID of r.PageID, or of the comment r.Ref on it, at r.At. The person must be able to open the page.
// An open reminder of the person with the same page, ref, note and time is returned instead of a second one.
func (s *Store) AddReminder(ctx context.Context, pv Viewer, userID int64, r Reminder) (Reminder, error) {
	p, err := pv.Access(ctx, userID, r.PageID)
	if err != nil {
		return Reminder{}, err
	}
	if err := s.checkReminderTime(r.At); err != nil {
		return Reminder{}, err
	}
	if r.Note, err = reminderNote(r.Note); err != nil {
		return Reminder{}, err
	}
	if r.Ref != "" {
		if r.Ref, err = s.reminderTarget(ctx, r.PageID, r.Ref); err != nil {
			return Reminder{}, err
		}
		if r.Ref == "" {
			return Reminder{}, i18n.Wrap(pages.ErrInvalid, "không còn bình luận này trên trang")
		}
	}
	r.PageTitle, r.At, r.Lost = p.Title, time.Unix(r.At.Unix(), 0).UTC(), false
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Reminder{}, err
	}
	defer tx.Rollback()
	err = tx.QueryRowContext(ctx, `SELECT id FROM reminders WHERE user_id = ? AND page_id = ? AND ref = ? AND note = ? AND due_at = ?`,
		userID, r.PageID, r.Ref, r.Note, r.At.Unix()).Scan(&r.ID)
	if err == nil {
		return r, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Reminder{}, err
	}
	err = tx.QueryRowContext(ctx, `INSERT INTO reminders(user_id, page_id, ref, note, due_at, created_at) SELECT ?1, ?2, ?3, ?4, ?5, ?6
		WHERE (SELECT count(*) FROM reminders WHERE user_id = ?1) < ?7 RETURNING id`,
		userID, r.PageID, r.Ref, r.Note, r.At.Unix(), s.now().Unix(), MaxReminders).Scan(&r.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return Reminder{}, i18n.Wrap(pages.ErrInvalid, "bạn đã có {0} lời nhắc đang chờ, hãy xoá bớt", MaxReminders)
	}
	if err != nil {
		return Reminder{}, err
	}
	return r, tx.Commit()
}

func (s *Store) reminderTarget(ctx context.Context, pageID, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	kind, id := ref[:1], ref[1:]
	query := map[string]string{
		"c": `SELECT CAST(id AS TEXT) FROM page_comments WHERE page_id = ?1 AND CAST(id AS TEXT) = ?2`,
		"g": `SELECT CAST(id AS TEXT) FROM page_guest_comments WHERE page_id = ?1 AND CAST(id AS TEXT) = ?2`,
		"f": `SELECT CAST(id AS TEXT) FROM attachments WHERE page_id = ?1 AND CAST(id AS TEXT) = ?2
			AND content_type IN ('application/pdf', 'image/png', 'image/jpeg', 'image/webp', 'image/gif')`,
		"t": `SELECT r.id FROM live_records c JOIN live_records r ON r.page_id = c.page_id AND r.coll = 'comments' AND r.deleted = 0
				AND r.id = COALESCE(NULLIF(json_extract(c.data, '$.parent'), ''), c.id) AND NOT COALESCE(json_extract(r.data, '$.gone'), 0)
			WHERE c.page_id = ?1 AND c.coll = 'comments' AND c.id = ?2 AND c.deleted = 0 AND NOT COALESCE(json_extract(c.data, '$.gone'), 0)`,
	}[kind]
	if query == "" {
		return "", nil
	}
	err := s.db.QueryRowContext(ctx, query, pageID, id).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return kind + id, err
}

// Reminders lists the open reminders of userID, the next one first.
func (s *Store) Reminders(ctx context.Context, pv Viewer, userID int64) ([]Reminder, error) {
	list, err := s.openReminders(ctx, userID)
	if err != nil {
		return nil, err
	}
	seen := map[string]*string{}
	for i := range list {
		r := &list[i]
		title, ok := seen[r.PageID]
		if !ok {
			if title, err = openTitle(ctx, pv, userID, r.PageID); err != nil {
				return nil, err
			}
			seen[r.PageID] = title
		}
		if title == nil {
			r.Lost, r.PageID, r.Ref = true, "", ""
			continue
		}
		r.PageTitle = *title
		if r.Ref, err = s.reminderTarget(ctx, r.PageID, r.Ref); err != nil {
			return nil, err
		}
	}
	return list, nil
}

func (s *Store) openReminders(ctx context.Context, userID int64) ([]Reminder, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, page_id, ref, note, due_at FROM reminders WHERE user_id = ? ORDER BY due_at, id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Reminder
	for rows.Next() {
		var r Reminder
		var at int64
		if err := rows.Scan(&r.ID, &r.PageID, &r.Ref, &r.Note, &at); err != nil {
			return nil, err
		}
		r.At = time.Unix(at, 0).UTC()
		out = append(out, r)
	}
	return out, rows.Err()
}

func openTitle(ctx context.Context, pv Viewer, userID int64, pageID string) (*string, error) {
	p, err := pv.Access(ctx, userID, pageID)
	if errors.Is(err, pages.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p.Title, nil
}

// SetReminder changes the time or the note of userID's open reminder; nil leaves it as it is. It works on a page that can
// no longer be opened too.
func (s *Store) SetReminder(ctx context.Context, userID, id int64, at *time.Time, note *string) error {
	var due sql.NullInt64
	var text sql.NullString
	if at != nil {
		if err := s.checkReminderTime(*at); err != nil {
			return err
		}
		due = sql.NullInt64{Int64: at.Unix(), Valid: true}
	}
	if note != nil {
		kept, err := reminderNote(*note)
		if err != nil {
			return err
		}
		text = sql.NullString{String: kept, Valid: true}
	}
	return oneReminder(s.db.ExecContext(ctx, `UPDATE reminders SET due_at = COALESCE(?, due_at), note = COALESCE(?, note) WHERE id = ? AND user_id = ?`,
		due, text, id, userID))
}

// DeleteReminder drops userID's open reminder.
func (s *Store) DeleteReminder(ctx context.Context, userID, id int64) error {
	return oneReminder(s.db.ExecContext(ctx, `DELETE FROM reminders WHERE id = ? AND user_id = ?`, id, userID))
}

func oneReminder(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		err = ErrNoReminder
	}
	return err
}

// FireReminders turns up to 200 due reminders into notes, the oldest first, and returns the notes. A reminder goes in the
// transaction that stores its note, so it is sent once. The notes are for a push only: no channel may get them.
func (s *Store) FireReminders(ctx context.Context) ([]Note, error) {
	now := s.now().Unix()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	notes, err := takeDue(ctx, tx, now)
	if err != nil || len(notes) == 0 {
		return nil, err
	}
	for i := range notes {
		n := &notes[i]
		n.CreatedAt = time.Unix(now, 0).UTC()
		if err := tx.QueryRowContext(ctx, `INSERT INTO notifications(user_id, kind, page_id, actor_id, ref, created_at) VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
			n.UserID, n.Kind, n.PageID, n.ActorID, n.Ref, now).Scan(&n.ID); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return notes, nil
}

func takeDue(ctx context.Context, tx *sql.Tx, now int64) ([]Note, error) {
	rows, err := tx.QueryContext(ctx, `DELETE FROM reminders WHERE id IN (SELECT id FROM reminders WHERE due_at <= ? ORDER BY due_at, id LIMIT ?)
		RETURNING id, user_id, page_id, ref, note, due_at`, now, fireAtOnce)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type due struct {
		id, at int64
		note   Note
	}
	var taken []due
	for rows.Next() {
		d := due{note: Note{Kind: KindReminder}}
		var ref reminderRef
		if err := rows.Scan(&d.id, &d.note.UserID, &d.note.PageID, &ref.Ref, &ref.Note, &d.at); err != nil {
			return nil, err
		}
		b, err := json.Marshal(ref)
		if err != nil {
			return nil, err
		}
		d.note.ActorID, d.note.Ref = d.note.UserID, string(b)
		taken = append(taken, d)
	}
	slices.SortFunc(taken, func(a, b due) int { return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.id, b.id)) })
	notes := make([]Note, len(taken))
	for i, d := range taken {
		notes[i] = d.note
	}
	return notes, rows.Err()
}

// OpenReminder is a fired reminder as its person may see it now.
func (s *Store) OpenReminder(ctx context.Context, pv Viewer, n Note) (Item, error) {
	title, err := openTitle(ctx, pv, n.UserID, n.PageID)
	if err != nil {
		return Item{}, err
	}
	return s.reminderItem(ctx, n, title)
}

func (s *Store) reminderItem(ctx context.Context, n Note, title *string) (Item, error) {
	var ref reminderRef
	if err := json.Unmarshal([]byte(n.Ref), &ref); err != nil {
		return Item{}, err
	}
	it := Item{Note: n, Memo: ref.Note}
	it.Ref = ""
	if title == nil {
		it.PageID = ""
		return it, nil
	}
	it.PageTitle = *title
	var err error
	it.Ref, err = s.reminderTarget(ctx, n.PageID, ref.Ref)
	return it, err
}

// ReminderPhrase is what the reminder n of an Item says, before the page title if it has a page; "" for other kinds.
func ReminderPhrase(n Note) string {
	switch {
	case n.Kind != KindReminder:
		return ""
	case n.PageID == "":
		return "Lời nhắc về một trang không còn mở được"
	case strings.HasPrefix(n.Ref, "f"):
		return "Lời nhắc của bạn về một tệp đính kèm"
	case n.Ref != "":
		return "Lời nhắc của bạn về một bình luận"
	}
	return "Lời nhắc của bạn"
}

// ReminderLine is ReminderPhrase in lang with the person's own note; "" for other kinds.
func ReminderLine(lang string, it Item) string {
	text := ReminderPhrase(it.Note)
	if text == "" {
		return ""
	}
	text = i18n.Phrase(lang, text)
	if it.Memo != "" {
		text += ": " + it.Memo
	}
	return text
}
