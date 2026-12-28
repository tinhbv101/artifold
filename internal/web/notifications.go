package web

import (
	"cmp"
	"encoding/json"
	"log"
	"net/http"
	"strings"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
)

// activityLimit is how many items /activity shows and marks read.
const activityLimit = 50

type activityItem struct {
	notify.Item
	Href, Text string
}

// Phrase is what a note about an approval or a reminder says; "" for other notes.
func (i activityItem) Phrase() string {
	return cmp.Or(notify.ApprovalText(i.Kind, i.Ref), notify.ReminderPhrase(i.Note))
}

// activityHref deep-links to the design thread, the comment panel or the page.
func activityHref(n notify.Item) string {
	href := "/a/" + n.PageID
	switch {
	case n.Kind == notify.KindReminder && n.PageID == "":
		return "/activity"
	case n.Kind == notify.KindOwner:
		return notify.OwnerPath(n.Note)
	case n.Kind == notify.KindBulk:
		return notify.BulkPath(n.Note)
	case n.Kind == notify.KindEvent:
		return notify.EventPath(n.Note)
	case n.Kind == notify.KindTimeOff:
		return notify.TimeOffPath
	case n.Kind == notify.KindGoal:
		return notify.GoalPath
	case notify.PasskeyText(n.Kind) != "":
		return notify.AccountPath(n.Kind)
	case notify.ApprovalText(n.Kind, n.Ref) != "":
		return notify.NotePath(n.Note)
	case n.Kind == notify.KindAutomation && strings.HasPrefix(n.Ref, "p"):
		return "/automations"
	case n.Kind == notify.KindAutomation:
		return href
	case n.Kind == notify.KindReviewRequest || n.Kind == notify.KindReviewDecision:
		return href + "#review"
	case (n.Kind == notify.KindAssign || n.Kind == notify.KindDue) && strings.HasPrefix(n.Ref, "k"):
		return href + "#card=" + n.Ref[1:]
	case (n.Kind == notify.KindAssign || n.Kind == notify.KindDue) && strings.HasPrefix(n.Ref, "b"):
		return href + "#block=" + n.Ref[1:]
	}
	return notify.CommentPath(n.PageID, n.Ref)
}

func itemOf(n notify.Item, lang string) activityItem {
	text := cmp.Or(notify.OwnerText(lang, n.Note, n.ActorName), notify.BulkText(lang, n.Note, n.ActorName), notify.EventText(lang, n.Note, n.ActorName), notify.TimeOffText(lang, n.Note, n.ActorName), notify.GoalText(lang, n.Note))
	if n.Kind == notify.KindReminder && n.PageID == "" {
		text = i18n.Phrase(lang, notify.ReminderPhrase(n.Note))
	}
	return activityItem{n, activityHref(n), text}
}

// unreadFunc counts lazily so fragments and JSON responses that never render the header skip the scan.
func (h pageHandlers) unreadFunc(r *http.Request, uid int64) func() int {
	return func() int {
		if uid == 0 {
			return 0
		}
		_, n, err := h.d.Notify.Feed(r.Context(), h.d.Pages, h.d.Auth, uid, 0, 0)
		if err != nil {
			log.Printf("unread count: %v", err)
		}
		return n
	}
}

// activity lists the newest notes and marks them read unless cross-site; items keep their old read state for this render.
func (h pageHandlers) activity(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	items, _, err := h.d.Notify.Feed(r.Context(), h.d.Pages, h.d.Auth, u.ID, 0, activityLimit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	ids, lang := []int64{}, i18n.ForRequest(r, u.Lang)
	list := make([]activityItem, 0, len(items))
	for _, n := range items {
		if !n.Read {
			ids = append(ids, n.ID)
		}
		list = append(list, itemOf(n, lang))
	}
	if ownSite(r) {
		if err := h.d.Notify.MarkRead(r.Context(), u.ID, ids); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	snoozed, err := h.d.Notify.SnoozedFeed(r.Context(), h.d.Pages, h.d.Auth, u.ID)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.data(r, "common.activity")
	if v.AccessRequests, err = h.d.Pages.AccessRequests(r.Context(), u, ""); err != nil {
		h.fail(w, r, err)
		return
	}
	if v.ToRead, err = h.d.Pages.ToRead(r.Context(), u); err != nil {
		h.fail(w, r, err)
		return
	}
	v.Activity = list
	for _, n := range snoozed {
		v.Snoozed = append(v.Snoozed, itemOf(n, lang))
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "activity", "layout", http.StatusOK, v)
}

func ownSite(r *http.Request) bool {
	site := r.Header.Get("Sec-Fetch-Site")
	return site == "" || site == "same-origin" || site == "none"
}

func (h pageHandlers) markPageRead(r *http.Request, uid int64, pageID string) {
	if !ownSite(r) {
		return
	}
	if err := h.d.Notify.MarkPageRead(r.Context(), uid, pageID); err != nil {
		log.Printf("mark page read %s: %v", pageID, err)
	}
}

func (h pageHandlers) readAll(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	if err := h.d.Notify.MarkRead(r.Context(), u.ID, nil); err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/activity", http.StatusSeeOther)
}

// people feeds the @mention picker.
func (h pageHandlers) people(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	list, err := notify.People(r.Context(), h.d.Pages, u.ID, r.PathValue("id"))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if u.External {
		list = withoutEmails(list)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(map[string]any{"people": list}); err != nil {
		log.Printf("people: %v", err)
	}
}
