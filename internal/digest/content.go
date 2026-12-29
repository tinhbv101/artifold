package digest

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"log"
	"net/url"
	"slices"
	"strings"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/live/tasks"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

const (
	maxItems  = 20
	maxNotes  = 500
	dueWindow = 7
	lateDays  = 30
)

type dueTask struct {
	page, fragment, title, due string
	assignees                  []int64
}

func (c Content) empty() bool {
	for _, s := range c.Sections {
		if len(s.Items) > 0 {
			return false
		}
	}
	return true
}

// loadWork reads each task board once, and the tasks of documents, and keeps what is given to someone and due from thirty days ago
// through the next seven days, by date.
func (s *Service) loadWork(ctx context.Context, now time.Time) []dueTask {
	from, to := now.AddDate(0, 0, -lateDays).Format(tasks.DateLayout), now.AddDate(0, 0, dueWindow).Format(tasks.DateLayout)
	out := s.loadBoards(ctx, from, to)
	if s.o.DocTasks != nil {
		found, err := s.o.DocTasks(ctx, from, to)
		if err != nil {
			log.Printf("digest: tasks of documents: %v", err)
		}
		for _, t := range found {
			out = append(out, dueTask{t.Page, "#block=" + url.QueryEscape(t.Block), t.Text, t.Due, []int64{t.Who}})
		}
	}
	slices.SortStableFunc(out, func(a, b dueTask) int { return cmp.Compare(a.due, b.due) })
	return out
}

func (s *Service) loadBoards(ctx context.Context, from, to string) []dueTask {
	ids, err := s.o.Pages.LivePageIDs(ctx, tasks.Kind.Name)
	if err != nil {
		log.Printf("digest: list task boards: %v", err)
		return nil
	}
	var out []dueTask
	for _, id := range ids {
		_, recs, err := s.o.Snapshot(ctx, id)
		if err != nil {
			log.Printf("digest: board %s: %v", id, err)
			continue
		}
		b := tasks.Load(recs)
		for _, col := range b.Columns() {
			if col.IsDone() {
				continue
			}
			for _, c := range b.Cards(col.ID) {
				if c.Due >= from && c.Due <= to && len(c.Assignees) > 0 {
					out = append(out, dueTask{id, "#card=" + url.QueryEscape(c.ID), c.Title, c.Due, c.Assignees})
				}
			}
		}
	}
	return out
}

func (s *Section) add(text, link string) {
	if len(s.Items) >= maxItems {
		s.More++
		return
	}
	s.Items = append(s.Items, Item{text, link})
}

func (s *Service) link(pageID, fragment string) string {
	return s.o.AppOrigin + "/a/" + url.PathEscape(pageID) + fragment
}

func (s *Service) content(ctx context.Context, sub subscriber, now time.Time, work []dueTask) (Content, error) {
	greeting := sub.name
	if greeting == "" {
		greeting = sub.email
	}
	c := Content{Greeting: greeting, Settings: s.o.AppOrigin + "/keys"}
	notes, shared, err := s.noteSections(ctx, sub)
	if err != nil {
		return c, err
	}
	coming, _ := slices.BinarySearchFunc(work, now.Format(tasks.DateLayout), func(t dueTask, day string) int { return cmp.Compare(t.due, day) })
	missed := slices.Clone(work[:coming])
	slices.Reverse(missed)
	late, err := s.taskSection(ctx, sub, "Việc đã quá hạn", missed)
	if err != nil {
		return c, err
	}
	due, err := s.taskSection(ctx, sub, "Việc đến hạn trong 7 ngày tới", work[coming:])
	if err != nil {
		return c, err
	}
	reviews, err := s.reviewSection(ctx, sub)
	if err != nil {
		return c, err
	}
	for _, sec := range []Section{notes, late, due, reviews, shared} {
		if len(sec.Items) > 0 {
			c.Sections = append(c.Sections, sec)
		}
	}
	return c, nil
}

func quote(title string) string { return "“" + title + "”" }

func (s *Service) noteSections(ctx context.Context, sub subscriber) (Section, Section, error) {
	notes := Section{Title: i18n.Phrase(sub.lang, "Thông báo chưa đọc")}
	shared := Section{Title: i18n.Phrase(sub.lang, "Trang mới được chia sẻ với bạn")}
	items, _, err := s.o.Notes.Feed(ctx, s.o.Pages, s.o.Users, sub.id, 0, maxNotes)
	if err != nil {
		return notes, shared, err
	}
	for _, it := range items {
		if it.Kind == "share" {
			if it.CreatedAt.After(sub.sentAt) {
				shared.add(i18n.Phrase(sub.lang, "{0} chia sẻ {1} với bạn", it.ActorName, quote(it.PageTitle)), s.link(it.PageID, ""))
			}
			continue
		}
		if !it.Read && it.Kind != "review_request" && it.Kind != notify.KindDue {
			text, fragment := noteLine(it, sub.lang)
			notes.add(text, s.noteLink(it, fragment))
		}
	}
	return notes, shared, nil
}

func (s *Service) noteLink(it notify.Item, fragment string) string {
	if notify.PasskeyText(it.Kind) != "" {
		return s.o.AppOrigin + notify.AccountPath(it.Kind)
	}
	if it.Kind == notify.KindOwner {
		return s.o.AppOrigin + notify.OwnerPath(it.Note)
	}
	if it.Kind == notify.KindBulk {
		return s.o.AppOrigin + notify.BulkPath(it.Note)
	}
	if it.Kind == notify.KindEvent {
		return s.o.AppOrigin + notify.EventPath(it.Note)
	}
	if it.Kind == notify.KindTimeOff {
		return s.o.AppOrigin + notify.TimeOffPath
	}
	if it.Kind == notify.KindGoal {
		return s.o.AppOrigin + notify.GoalPath
	}
	if notify.ApprovalText(it.Kind, it.Ref) != "" {
		return s.o.AppOrigin + notify.NotePath(it.Note)
	}
	if it.Kind == notify.KindReminder && it.PageID == "" {
		return s.o.AppOrigin + "/activity"
	}
	return s.link(it.PageID, fragment)
}

func noteLine(it notify.Item, lang string) (string, string) {
	actor, title := it.ActorName, quote(it.PageTitle)
	if actor == "" {
		actor = i18n.Phrase(lang, "Ai đó")
	}
	tr := func(vi string) string { return i18n.Phrase(lang, vi, actor, title) }
	task := ""
	if id, ok := strings.CutPrefix(it.Ref, "k"); ok && id != "" {
		task = "#card=" + url.QueryEscape(id)
	} else if id, ok := strings.CutPrefix(it.Ref, "b"); ok && id != "" {
		task = "#block=" + url.QueryEscape(id)
	}
	if text := cmp.Or(notify.OwnerText(lang, it.Note, actor), notify.BulkText(lang, it.Note, actor), notify.EventText(lang, it.Note, actor), notify.TimeOffText(lang, it.Note, actor), notify.GoalText(lang, it.Note)); text != "" {
		return text, ""
	}
	if text := notify.ReminderPhrase(it.Note); text != "" {
		return reminderLine(it, i18n.Phrase(lang, text))
	}
	if text := notify.ApprovalText(it.Kind, it.Ref); text != "" {
		return i18n.Phrase(lang, text, actor) + ": " + title, ""
	}
	switch it.Kind {
	case notify.KindPasskey, notify.KindPasskeyRemoved, notify.KindPasskeyClone, notify.KindNewDevice:
		return i18n.Phrase(lang, notify.PasskeyText(it.Kind), it.Ref), ""
	case "mention":
		return tr("{0} nhắc bạn trong {1}"), ""
	case "reply":
		return tr("{0} trả lời bình luận trong {1}"), ""
	case "review_decision":
		return tr("{0} đã phản hồi yêu cầu duyệt {1}"), "#review"
	case notify.KindAssign:
		return tr("{0} giao việc cho bạn trong {1}"), task
	case notify.KindSuggest:
		return tr("{0} đề xuất sửa {1}"), ""
	case notify.KindVersion:
		return tr("{0} đăng phiên bản mới của {1}"), ""
	case notify.KindAudience:
		return tr("{0} cho thêm người xem {1}, qua trang cha"), ""
	case notify.KindAutomation:
		return i18n.Phrase(lang, "Tự động hoá: {0}", it.Ref[min(1, len(it.Ref)):]), ""
	case notify.KindRetention:
		return i18n.Phrase(lang, "{0} lâu không được sửa và sẽ vào thùng rác từ ngày {1}", title, it.Ref), ""
	}
	return tr("{0} bình luận trong {1}"), ""
}

func reminderLine(it notify.Item, text string) (string, string) {
	if it.PageID != "" {
		text += ": " + quote(it.PageTitle)
	}
	if it.Memo != "" {
		text += " – " + it.Memo
	}
	if thread, ok := strings.CutPrefix(it.Ref, "t"); ok {
		return text, "#thread=" + url.QueryEscape(thread)
	}
	return text, ""
}

// canView re-checks access now; a page the user lost or that was trashed gives ok false.
func (s *Service) canView(ctx context.Context, uid int64, pageID string) (pages.Page, bool, error) {
	p, err := s.o.Pages.Access(ctx, uid, pageID)
	if errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) {
		return p, false, nil
	}
	return p, err == nil, err
}

func (s *Service) taskSection(ctx context.Context, sub subscriber, title string, work []dueTask) (Section, error) {
	sec := Section{Title: i18n.Phrase(sub.lang, title)}
	for _, c := range work {
		if !slices.Contains(c.assignees, sub.id) {
			continue
		}
		p, ok, err := s.canView(ctx, sub.id, c.page)
		if err != nil {
			return sec, err
		}
		if !ok {
			continue
		}
		day := c.due
		if t, err := time.Parse(tasks.DateLayout, c.due); err == nil {
			day = t.Format("02/01")
		}
		sec.add(i18n.Phrase(sub.lang, "{0} (hạn {1}) trong {2}", quote(c.title), day, quote(p.Title)), s.link(c.page, c.fragment))
	}
	return sec, nil
}

func (s *Service) reviewSection(ctx context.Context, sub subscriber) (Section, error) {
	sec := Section{Title: i18n.Phrase(sub.lang, "Chờ bạn duyệt")}
	rows, err := s.o.DB.QueryContext(ctx, `SELECT r.page_id, rr.requested_by FROM review_reviewers r
		JOIN review_rounds rr ON rr.page_id = r.page_id AND rr.round = r.round
		WHERE r.reviewer_id = ? AND r.decision = ?
			AND r.round = (SELECT MAX(round) FROM review_rounds WHERE page_id = r.page_id)
		ORDER BY rr.created_at DESC`, sub.id, pages.DecisionPending)
	if err != nil {
		return sec, err
	}
	type waiting struct {
		page string
		by   int64
	}
	var list []waiting
	for rows.Next() {
		var w waiting
		if err := rows.Scan(&w.page, &w.by); err != nil {
			rows.Close()
			return sec, err
		}
		list = append(list, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return sec, err
	}
	for _, w := range list {
		p, ok, err := s.canView(ctx, sub.id, w.page)
		if err != nil {
			return sec, err
		}
		if !ok {
			continue
		}
		name, err := s.name(ctx, w.by)
		if err != nil {
			return sec, err
		}
		sec.add(i18n.Phrase(sub.lang, "{0} – {1} nhờ bạn duyệt", quote(p.Title), name), s.link(w.page, "#review"))
	}
	return sec, nil
}

func (s *Service) name(ctx context.Context, uid int64) (string, error) {
	u, err := s.o.Users.UserByID(ctx, uid)
	if errors.Is(err, sql.ErrNoRows) {
		return "Ai đó", nil
	}
	if err != nil {
		return "", err
	}
	if u.Name != "" {
		return u.Name, nil
	}
	return u.Email, nil
}
