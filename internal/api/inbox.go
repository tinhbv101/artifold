package api

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

const myThreadsLimit = 100

func (a api) snoozedNotifications(r *http.Request, u auth.User) (int, any, error) {
	items, err := a.d.Notify.SnoozedFeed(r.Context(), a.d.Pages, a.d.Auth, u.ID)
	if err != nil {
		return 0, nil, err
	}
	out := make([]noteJSON, 0, len(items))
	for _, n := range items {
		out = append(out, toNoteJSON(n, u.Lang))
	}
	return http.StatusOK, map[string]any{"items": out}, nil
}

func (a api) snoozeNotification(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		ID     int64  `json:"id"`
		Preset string `json:"preset"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	until, err := notify.SnoozeUntil(in.Preset, time.Now())
	if err != nil {
		return 0, nil, fmt.Errorf("%w: preset must be 1h, tomorrow, next_week or off", pages.ErrInvalid)
	}
	err = a.d.Notify.Snooze(r.Context(), u.ID, in.ID, until)
	if errors.Is(err, notify.ErrNoNote) {
		return 0, nil, pages.ErrNotFound
	}
	if err != nil {
		return 0, nil, err
	}
	n, err := a.unread(r.Context(), u.ID)
	if err != nil {
		return 0, nil, err
	}
	out := map[string]any{"unread": n}
	if !until.IsZero() {
		out["snoozed_until"] = ts(until)
	}
	return http.StatusOK, out, nil
}

func (a api) getWatch(r *http.Request, u auth.User) (int, any, error) {
	id := r.PathValue("id")
	if _, err := a.d.Pages.Access(r.Context(), u.ID, id); err != nil {
		return 0, nil, err
	}
	mode, err := a.d.Notify.Watch(r.Context(), u.ID, id)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]string{"mode": mode}, nil
}

func (a api) setWatch(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		Mode string `json:"mode"`
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	id := r.PathValue("id")
	if _, err := a.d.Pages.Access(r.Context(), u.ID, id); err != nil {
		return 0, nil, err
	}
	err := a.d.Notify.SetWatch(r.Context(), u.ID, id, in.Mode)
	if errors.Is(err, notify.ErrBadWatch) {
		return 0, nil, fmt.Errorf("%w: mode must be default, watch or mute", pages.ErrInvalid)
	}
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]string{"mode": in.Mode}, nil
}

type threadJSON struct {
	PageID    string `json:"page_id"`
	PageTitle string `json:"page_title"`
	Kind      string `json:"kind"`
	Ref       string `json:"ref"`
	Snippet   string `json:"snippet"`
	Unread    bool   `json:"unread"`
	UpdatedAt string `json:"updated_at"`
}

func (a api) myThreads(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Notify.MyThreads(r.Context(), a.d.Pages, u.ID, myThreadsLimit)
	if err != nil {
		return 0, nil, err
	}
	out := make([]threadJSON, 0, len(list))
	for _, t := range list {
		out = append(out, threadJSON{t.PageID, t.PageTitle, t.Kind, t.Ref, t.Snippet, t.Unread, ts(t.UpdatedAt)})
	}
	return http.StatusOK, map[string]any{"items": out}, nil
}
