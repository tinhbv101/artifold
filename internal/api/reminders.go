package api

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

type reminderJSON struct {
	ID        int64  `json:"id"`
	At        string `json:"at"`
	Note      string `json:"note"`
	PageID    string `json:"page_id,omitempty"`
	PageTitle string `json:"page_title,omitempty"`
	Ref       string `json:"ref,omitempty"`
	Lost      bool   `json:"lost,omitempty"`
}

func toReminderJSON(r notify.Reminder) reminderJSON {
	return reminderJSON{r.ID, ts(r.At), r.Note, r.PageID, r.PageTitle, r.Ref, r.Lost}
}

func (a api) reminderRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/reminders", j(a.listReminders))
	mux.Handle("POST /api/v1/pages/{id}/reminders", j(a.addReminder))
	mux.Handle("PATCH /api/v1/reminders/{rid}", j(a.setReminder))
	mux.Handle("DELETE /api/v1/reminders/{rid}", j(a.deleteReminder))
}

func (a api) listReminders(r *http.Request, u auth.User) (int, any, error) {
	list, err := a.d.Notify.Reminders(r.Context(), a.d.Pages, u.ID)
	if err != nil {
		return 0, nil, err
	}
	out := make([]reminderJSON, 0, len(list))
	for _, m := range list {
		out = append(out, toReminderJSON(m))
	}
	return http.StatusOK, map[string]any{"items": out}, nil
}

func reminderTime(s string) (time.Time, error) {
	at, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return at, i18n.Wrap(pages.ErrInvalid, "giờ nhắc không hợp lệ")
	}
	return at, nil
}

func (a api) addReminder(r *http.Request, u auth.User) (int, any, error) {
	var in struct {
		At, Note, Ref string
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	at, err := reminderTime(in.At)
	if err != nil {
		return 0, nil, err
	}
	m, err := a.d.Notify.AddReminder(r.Context(), a.d.Pages, u.ID, notify.Reminder{PageID: r.PathValue("id"), Ref: in.Ref, Note: in.Note, At: at})
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, toReminderJSON(m), nil
}

func reminderDone(err error) (int, any, error) {
	if errors.Is(err, notify.ErrNoReminder) {
		err = pages.ErrNotFound
	}
	return http.StatusNoContent, nil, err
}

func (a api) setReminder(r *http.Request, u auth.User) (int, any, error) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	var in struct {
		At, Note *string
	}
	if err := readJSON(r, &in); err != nil {
		return 0, nil, err
	}
	var at *time.Time
	if in.At != nil {
		t, err := reminderTime(*in.At)
		if err != nil {
			return 0, nil, err
		}
		at = &t
	}
	return reminderDone(a.d.Notify.SetReminder(r.Context(), u.ID, id, at, in.Note))
}

func (a api) deleteReminder(r *http.Request, u auth.User) (int, any, error) {
	id, err := strconv.ParseInt(r.PathValue("rid"), 10, 64)
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	return reminderDone(a.d.Notify.DeleteReminder(r.Context(), u.ID, id))
}
