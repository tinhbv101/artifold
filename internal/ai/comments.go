package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"time"

	"teampages/internal/live"
)

// BotWriter commits a batch attributed to a named bot; live.Server implements it.
type BotWriter interface {
	EditAsBot(ctx context.Context, pageID, kind, name string, maxOps int, fn live.EditFunc) (int64, error)
}

// anchorField is the field a reply copies from its comment so the kind's validator accepts it.
var anchorField = map[string]string{"board": "", "doc": "block", "design": "board"}

// UserMessage is the text a user may see for err: the mapped Vietnamese message, never upstream detail.
func UserMessage(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Error()
	}
	return (&Error{Kind: KindUpstream}).Error()
}

// BotName is how an AI reply is signed in a thread.
func BotName(asker string) string { return "AI (" + asker + ")" }

// Placeholder is the text an AI reply shows until the provider answers.
const Placeholder = "AI đang trả lời…"

// ReplyTimeout bounds one background "@ai" answer.
const ReplyTimeout = 90 * time.Second

var errNothingToAsk = inputErr("Không có câu hỏi @ai nào của bạn đang chờ trả lời trong trang này.")

type threadAsk struct {
	id, question string
	data         map[string]json.RawMessage
}

// latestAsk finds the asker's newest "@ai" comment that has no AI reply yet.
func latestAsk(recs []live.Record, uid int64, anchor string) (threadAsk, bool) {
	answered := map[string]bool{}
	for _, r := range recs {
		if r.Coll == "comments" && !r.Deleted {
			answered[r.ID] = true
		}
	}
	var best threadAsk
	var bestSeq int64 = -1
	for _, r := range recs {
		if r.Coll != "comments" || r.Deleted || r.Seq < bestSeq || answered[replyID(r.ID)] {
			continue
		}
		var d map[string]json.RawMessage
		var text, parent string
		var by, gone int64
		if json.Unmarshal(r.Data, &d) != nil || json.Unmarshal(d["text"], &text) != nil || json.Unmarshal(d["uid"], &by) != nil || by != uid {
			continue
		}
		_ = json.Unmarshal(d["gone"], &gone)
		q, ok := IsAsk(text)
		if !ok || gone == 1 {
			continue
		}
		_ = json.Unmarshal(d["parent"], &parent)
		if parent == "" {
			parent = r.ID
		}
		p, _ := json.Marshal(parent)
		data := map[string]json.RawMessage{"parent": p}
		if anchor != "" {
			data[anchor] = d[anchor]
		}
		best, bestSeq = threadAsk{id: r.ID, question: q, data: data}, r.Seq
	}
	return best, bestSeq >= 0
}

func replyID(commentID string) string {
	sum := sha256.Sum256([]byte(commentID))
	return "ai" + hex.EncodeToString(sum[:8])
}

func withText(data map[string]json.RawMessage, text string) json.RawMessage {
	out := maps.Clone(data)
	out["text"], _ = json.Marshal(text)
	b, _ := json.Marshal(out)
	return b
}

// ReplyInThread answers the asker's newest unanswered "@ai" comment in a board, doc or design thread with the asker's own key.
// It writes a placeholder reply at once and fills it in the background; done closes when the reply is final.
func (s *Service) ReplyInThread(ctx context.Context, w BotWriter, pageID, kind string, a live.Author) (<-chan struct{}, error) {
	anchor, ok := anchorField[kind]
	if !ok || a.ID == 0 || a.Guest {
		return nil, errNothingToAsk
	}
	if !HasKey(ctx, s, a.ID) {
		return nil, &Error{Kind: KindNoKey}
	}
	var ask threadAsk
	name := BotName(a.Name)
	if _, err := w.EditAsBot(ctx, pageID, kind, name, 1, func(_ int64, recs []live.Record) ([]live.Op, error) {
		found, ok := latestAsk(recs, a.ID, anchor)
		if !ok {
			return nil, errNothingToAsk
		}
		ask = found
		return []live.Op{{Op: "set", Coll: "comments", ID: replyID(found.id), Data: withText(found.data, Placeholder)}}, nil
	}); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() {
			if p := recover(); p != nil {
				log.Printf("ai reply %s: panic: %v", pageID, p)
			}
		}()
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), ReplyTimeout)
		defer cancel()
		reply := s.AskOrMessage(bg, a.ID, pageID, ask.question)
		id := replyID(ask.id)
		if _, err := w.EditAsBot(bg, pageID, kind, name, 1, func(_ int64, recs []live.Record) ([]live.Op, error) {
			if !placeholderLive(recs, id) {
				return nil, nil
			}
			return []live.Op{{Op: "set", Coll: "comments", ID: id, Data: withText(ask.data, reply)}}, nil
		}); err != nil {
			log.Printf("ai reply %s: %v", pageID, err)
		}
	}()
	return done, nil
}

// AskOrMessage answers question, or gives the message a user may see when the provider fails or panics.
func (s *Service) AskOrMessage(ctx context.Context, uid int64, pageID, question string) (reply string) {
	defer func() {
		if p := recover(); p != nil {
			log.Printf("ai ask %s: panic: %v", pageID, p)
			reply = UserMessage(&Error{Kind: KindUpstream})
		}
	}()
	reply, err := s.Ask(ctx, uid, pageID, question)
	if err != nil {
		return UserMessage(err)
	}
	return reply
}

func placeholderLive(recs []live.Record, id string) bool {
	for _, r := range recs {
		if r.Coll != "comments" || r.ID != id || r.Deleted {
			continue
		}
		var d struct {
			Gone int `json:"gone"`
		}
		return json.Unmarshal(r.Data, &d) == nil && d.Gone != 1
	}
	return false
}
