package channels

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/notify"
	"teampages/internal/pages"
)

const (
	maxLines      = 20
	maxPending    = 500
	maxTitleRunes = 120
	testText      = "Artifold: tin nhắn thử. Kênh này sẽ nhận bình luận, nhắc tên và chia sẻ trên các trang của nhóm."
)

var rank = map[string]int{"comment": 1, "reply": 2, "mention": 3, "share": 4, notify.KindReviewRequest: 5, notify.KindReviewDecision: 5, notify.KindAssign: 6}

type event struct {
	actor      int64
	page, kind string
}

// Enqueue turns one notify batch into one event; it never blocks and drops events past the cap.
func (s *Service) Enqueue(notes []notify.Note) {
	if len(notes) == 0 {
		return
	}
	ev := event{actor: notes[0].ActorID, page: notes[0].PageID}
	for _, n := range notes {
		if rank[n.Kind] > rank[ev.kind] {
			ev.kind = n.Kind
		}
	}
	if notes[0].Kind == notify.KindAutomation || notes[0].Kind == notify.KindVersion || notes[0].Kind == notify.KindAudience || notes[0].Kind == notify.KindOwner || notes[0].Kind == notify.KindEvent || notes[0].Kind == notify.KindTimeOff || notes[0].Kind == notify.KindGoal || notes[0].Kind == notify.KindReminder || notify.PasskeyText(notes[0].Kind) != "" || notify.ApprovalText(notes[0].Kind, notes[0].Ref) != "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if notes[0].Kind == notify.KindBulk {
		for _, id := range notify.BulkShared(notes[0]) {
			if one := (event{ev.actor, id, "share"}); !slices.Contains(s.pending, one) {
				s.add(one)
			}
		}
		return
	}
	s.add(ev)
}

func (s *Service) add(ev event) {
	if len(s.pending) >= maxPending {
		s.dropped++
		return
	}
	s.pending = append(s.pending, ev)
}

// Run posts the queued events once a minute until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(s.every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.flush(ctx)
		}
	}
}

func (s *Service) flush(ctx context.Context) {
	s.mu.Lock()
	evs, dropped := s.pending, s.dropped
	s.pending, s.dropped = nil, 0
	s.mu.Unlock()
	if dropped > 0 {
		log.Printf("channels: queue full, dropped %d events", dropped)
	}
	if len(evs) == 0 {
		return
	}
	lines := s.lines(ctx, evs)
	if len(lines) == 0 {
		return
	}
	targets, err := s.load(ctx, 0, true)
	if err != nil {
		log.Printf("channels: %v", err)
		return
	}
	for _, t := range targets {
		mine := slices.DeleteFunc(slices.Clone(lines), func(l line) bool { return l.workspace != t.WorkspaceID })
		if len(mine) > 0 {
			s.deliver(ctx, t, mine)
		}
	}
}

type line struct {
	actor, action, title, link string
	workspace                  int64
}

func (s *Service) lines(ctx context.Context, evs []event) []line {
	var out []line
	shared := map[event]bool{}
	for _, ev := range evs {
		if ev.kind == "share" {
			if shared[ev] {
				continue
			}
			shared[ev] = true
		}
		p, err := s.pages.Access(ctx, ev.actor, ev.page)
		if err != nil {
			if !errors.Is(err, pages.ErrNotFound) {
				log.Printf("channels: page %s: %v", ev.page, err)
			}
			continue
		}
		if p.TeamAccess == pages.RoleNone {
			continue
		}
		u, err := s.users.UserByID(ctx, ev.actor)
		if err != nil {
			log.Printf("channels: user %d: %v", ev.actor, err)
			continue
		}
		name := u.Name
		if name == "" {
			name = u.Email
		}
		out = append(out, line{actor: name, action: action(ev.kind), title: clip(p.Title), link: s.appOrigin + "/a/" + p.ID, workspace: p.WorkspaceID})
	}
	return out
}

func action(kind string) string {
	switch kind {
	case "mention":
		return "nhắc đến một thành viên trong"
	case "reply":
		return "trả lời bình luận trong"
	case "share":
		return "chia sẻ trang"
	case notify.KindReviewRequest:
		return "gửi yêu cầu duyệt"
	case notify.KindReviewDecision:
		return "phản hồi yêu cầu duyệt"
	case notify.KindAssign:
		return "giao việc trong"
	case notify.KindSuggest:
		return "đề xuất sửa"
	}
	return "bình luận trong"
}

func clip(s string) string {
	r := []rune(s)
	if len(r) <= maxTitleRunes {
		return s
	}
	return string(r[:maxTitleRunes]) + "…"
}

var slackEscape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

func render(kind, lang string, lines []line) string {
	esc := func(s string) string { return s }
	if kind == KindSlack {
		esc = slackEscape.Replace
	}
	shown := lines[:min(len(lines), maxLines)]
	out := make([]string, 0, len(shown)+1)
	for _, l := range shown {
		out = append(out, fmt.Sprintf("%s %s “%s”: %s", esc(l.actor), i18n.Phrase(lang, l.action), esc(l.title), l.link))
	}
	if extra := len(lines) - len(shown); extra > 0 {
		out = append(out, i18n.Phrase(lang, "… và {0} hoạt động khác", extra))
	}
	return strings.Join(out, "\n")
}

// Test posts a fixed message to one channel now.
func (s *Service) Test(ctx context.Context, id int64) error {
	if id <= 0 {
		return pages.ErrNotFound
	}
	targets, err := s.load(ctx, id, true)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return pages.ErrNotFound
	}
	return s.post(ctx, targets[0], i18n.Phrase(targets[0].Lang, testText))
}

func (s *Service) deliver(ctx context.Context, t target, lines []line) {
	text := render(t.Kind, t.Lang, lines)
	err := s.post(ctx, t, text)
	if err != nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-time.After(s.retryDelay):
			err = s.post(ctx, t, text)
		}
	}
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		log.Printf("channels: %d %s: %v", t.ID, t.Name, err)
	}
	if s.onResult != nil {
		s.onResult(err)
	}
}

func (s *Service) post(ctx context.Context, t target, text string) error {
	var endpoint string
	var body any
	switch t.Kind {
	case KindSlack:
		endpoint, body = s.slackBase+t.Path, map[string]any{"text": text}
	case KindTelegram:
		endpoint = s.telegramBase + "/bot" + t.Token + "/sendMessage"
		body = map[string]any{"chat_id": t.Chat, "text": text, "disable_web_page_preview": true}
	default:
		return fmt.Errorf("unknown kind %q", t.Kind)
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(b))
	if err != nil {
		return errors.New(t.Kind + ": bad request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		return transportErr(err)
	}
	resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s: HTTP %d", t.Kind, resp.StatusCode)
	}
	return nil
}

func transportErr(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err
	}
	return err
}
