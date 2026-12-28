package notify

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"slices"

	"teampages/internal/i18n"
	"teampages/internal/pages"
)

// KindOwner tells the old and the new owner that pages changed hands. Its page is set only for one page that the reader
// can open; Ref holds the words, so a page the old owner lost is still named as they knew it.
const KindOwner = "owner"

// Self means that the new owner took the pages, Other that the old owner did not give them, Tasks that a task board was
// among them.
type ownerRef struct {
	New   bool                `json:"new,omitempty"`
	Self  bool                `json:"self,omitempty"`
	Other bool                `json:"other,omitempty"`
	Tasks bool                `json:"tasks,omitempty"`
	Count int                 `json:"n"`
	Title string              `json:"title,omitempty"`
	From  string              `json:"from,omitempty"`
	To    string              `json:"to"`
	Stops pages.HandoverStops `json:"stops"`
	Hooks pages.HandoverHooks `json:"hooks"`
}

// Handover stores one note for the old owner and one for the new one, however many pages changed hands.
func (s *Service) Handover(ctx context.Context, ev pages.HandoverEvent) {
	ref := ownerRef{Self: ev.Actor.ID == ev.To.ID, Other: ev.Actor.ID != ev.From.ID, Count: len(ev.Pages), From: cmp.Or(ev.From.Name, ev.From.Email), To: cmp.Or(ev.To.Name, ev.To.Email), Stops: ev.Stops, Hooks: ev.Hooks}
	ref.Tasks = slices.ContainsFunc(ev.Pages, func(p pages.HandoverPage) bool { return p.LiveKind == "tasks" })
	var page string
	if len(ev.Pages) == 1 {
		page, ref.Title = ev.Pages[0].ID, ev.Pages[0].Title
	}
	var notes []Note
	for _, uid := range []int64{ev.From.ID, ev.To.ID} {
		ref.New = uid == ev.To.ID
		words, err := json.Marshal(ref)
		if err != nil {
			log.Printf("notify handover: %v", err)
			return
		}
		n := Note{UserID: uid, ActorID: ev.Actor.ID, Kind: KindOwner, Ref: string(words)}
		if page != "" {
			_, err := s.pages.Access(ctx, uid, page)
			if err == nil {
				n.PageID = page
			} else if !errors.Is(err, pages.ErrNotFound) {
				log.Printf("notify handover %s: %v", page, err)
			}
		}
		notes = append(notes, n)
	}
	if err := s.insert(ctx, notes); err != nil {
		log.Printf("notify handover: %v", err)
	}
}

// StopNames are the phrases for what a handover turns off.
func StopNames(s pages.HandoverStops) []string {
	var out []string
	for _, x := range []struct {
		n    int
		name string
	}{{s.Links, "liên kết công khai"}, {s.Files, "tệp đính kèm công khai"}, {s.Sites, "chỗ trên trang web của chủ cũ"},
		{s.Public, "dữ liệu công khai, câu trả lời hoặc tệp từ khách"}, {s.Sources, "dữ liệu Notion của chủ cũ"}} {
		if x.n > 0 {
			out = append(out, x.name)
		}
	}
	return out
}

// OwnerText is what a KindOwner note says; "" for other kinds.
func OwnerText(lang string, n Note, actor string) string {
	var r ownerRef
	if n.Kind != KindOwner || json.Unmarshal([]byte(n.Ref), &r) != nil {
		return ""
	}
	var text string
	switch {
	case r.New && r.Self && r.Title != "":
		text = i18n.Phrase(lang, "Bạn đã nhận trang “{0}” và là chủ mới.", r.Title)
	case r.New && r.Self:
		text = i18n.Phrase(lang, "Bạn đã nhận {0} trang và là chủ mới.", r.Count)
	case r.New && r.Title != "":
		text = i18n.Phrase(lang, "{0} đã chuyển trang “{1}” cho bạn. Bạn là chủ mới, chỉ bạn chuyển lại được.", actor, r.Title)
	case r.New:
		text = i18n.Phrase(lang, "{0} đã chuyển {1} trang cho bạn. Bạn là chủ mới, chỉ bạn chuyển lại được.", actor, r.Count)
	case r.Self && r.Title != "":
		text = i18n.Phrase(lang, "{0} đã lấy trang “{1}” của bạn và là chủ mới.", actor, r.Title)
	case r.Self:
		text = i18n.Phrase(lang, "{0} đã lấy {1} trang của bạn và là chủ mới.", actor, r.Count)
	case r.Other && r.Title != "":
		text = i18n.Phrase(lang, "{0} đã chuyển trang “{1}” của bạn cho {2}.", actor, r.Title, r.To)
	case r.Other:
		text = i18n.Phrase(lang, "{0} đã chuyển {1} trang của bạn cho {2}.", actor, r.Count, r.To)
	case r.Title != "":
		text = i18n.Phrase(lang, "Trang “{0}” của bạn đã được chuyển cho {1}.", r.Title, r.To)
	default:
		text = i18n.Phrase(lang, "{0} trang của bạn đã được chuyển cho {1}.", r.Count, r.To)
	}
	if stopped := StopNames(r.Stops); len(stopped) > 0 {
		text += " " + i18n.Phrase(lang, "Đã tắt: {0}.", i18n.PhraseList(lang, stopped))
	}
	if r.Hooks.Run > 0 {
		text += " " + i18n.Phrase(lang, "Vẫn chạy: {0} tự động hoá hoặc webhook của {1}.", r.Hooks.Run, r.From)
	}
	if r.Hooks.End > 0 {
		text += " " + i18n.Phrase(lang, "Dừng: {0} tự động hoá hoặc webhook của {1}, trừ khi người đó còn đủ quyền qua nhóm, cả team hoặc trang cha.", r.Hooks.End, r.From)
	}
	switch {
	case r.Tasks && r.Other:
		text += " " + i18n.Phrase(lang, "Bảng việc: chủ mới chỉ thấy giờ ghi từ lúc chuyển, không thấy giờ cũ; chủ cũ chỉ còn thấy giờ của mình.")
	case r.Tasks:
		text += " " + i18n.Phrase(lang, "Bảng việc: chủ mới thấy mọi giờ đã ghi, kể cả giờ cũ; chủ cũ chỉ còn thấy giờ của mình.")
	}
	return text
}

// OwnerPath is the app path a KindOwner note opens.
func OwnerPath(n Note) string {
	if n.PageID == "" {
		return "/"
	}
	return "/a/" + n.PageID
}
