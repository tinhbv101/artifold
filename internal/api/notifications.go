package api

import (
	"cmp"
	"context"
	"log"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
)

type noteJSON struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	ActorName string `json:"actor_name"`
	Ref       string `json:"ref"`
	CreatedAt string `json:"created_at"`
	Read      bool   `json:"read"`
	Snoozed   string `json:"snoozed_until,omitempty"`
}

func toNoteJSON(n notify.Item, lang string) noteJSON {
	if text := notify.PasskeyText(n.Kind); text != "" {
		n.Kind, n.Ref = notify.KindAutomation, "p"+i18n.Phrase(lang, text, n.Ref)
	}
	if text := notify.ApprovalText(n.Kind, n.Ref); text != "" {
		n.Kind, n.Ref = notify.KindAutomation, "a"+i18n.Phrase(lang, text, n.ActorName)
	}
	if text := cmp.Or(notify.OwnerText(lang, n.Note, n.ActorName), notify.BulkText(lang, n.Note, n.ActorName), notify.EventText(lang, n.Note, n.ActorName), notify.TimeOffText(lang, n.Note, n.ActorName), notify.GoalText(lang, n.Note)); text != "" {
		n.Kind, n.Ref = notify.KindAutomation, "p"+text
	}
	if text := notify.ReminderLine(lang, n); text != "" {
		n.Kind, n.Ref = notify.KindAutomation, map[bool]string{true: "a", false: "p"}[n.PageID != ""]+text
	}
	out := noteJSON{n.ID, n.Kind, n.PageID, n.PageTitle, n.ActorName, n.Ref, ts(n.CreatedAt), n.Read, ""}
	if !n.SnoozedUntil.IsZero() {
		out.Snoozed = ts(n.SnoozedUntil)
	}
	return out
}

// unread counts the user's unread notes on pages they can still view.
func (a api) unread(ctx context.Context, uid int64) (int, error) {
	_, n, err := a.d.Notify.Feed(ctx, a.d.Pages, a.d.Auth, uid, 0, 0)
	return n, err
}

// badge is unread for core endpoints: a notifications failure is logged and shows as 0.
func (a api) badge(ctx context.Context, uid int64) int {
	n, err := a.unread(ctx, uid)
	if err != nil {
		log.Printf("unread count: %v", err)
		return 0
	}
	return n
}

func (a api) listNotifications(r *http.Request, u auth.User) (int, any, error) {
	q := r.URL.Query()
	if q.Get("snoozed") == "1" {
		return a.snoozedNotifications(r, u)
	}
	limit, err := strconv.Atoi(q.Get("limit"))
	if err != nil {
		limit = 50
	}
	limit = min(max(limit, 1), 100)
	before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
	items, unread, err := a.d.Notify.Feed(r.Context(), a.d.Pages, a.d.Auth, u.ID, before, limit)
	if err != nil {
		return 0, nil, err
	}
	out := make([]noteJSON, 0, len(items))
	for _, n := range items {
		out = append(out, toNoteJSON(n, u.Lang))
	}
	return http.StatusOK, map[string]any{"items": out, "unread": unread}, nil
}

func (a api) readNotifications(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		IDs    []int64 `json:"ids"`
		All    bool    `json:"all"`
		PageID string  `json:"page_id"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	// The store reads nil ids as "all", so only an explicit all may pass nil.
	ids := in.IDs
	if in.All {
		ids = nil
	} else if ids == nil {
		ids = []int64{}
	}
	var err error
	if !in.All && in.PageID != "" {
		err = a.d.Notify.MarkPageRead(r.Context(), u.ID, in.PageID)
	} else {
		err = a.d.Notify.MarkRead(r.Context(), u.ID, ids)
	}
	if err != nil {
		return 0, nil, err
	}
	n, err := a.unread(r.Context(), u.ID)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]int{"unread": n}, nil
}

// people lists who can view the page, with the token that mentions each one.
func (a api) people(r *http.Request, u auth.User) (int, any, error) {
	list, err := notify.People(r.Context(), a.d.Pages, u.ID, r.PathValue("id"))
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]any{"people": list}, nil
}
