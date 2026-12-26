package web

import (
	"errors"
	"net/http"
	"time"

	"teampages/internal/auth"
	"teampages/internal/i18n"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

type reminderHandlers struct{ pageHandlers }

func (h reminderHandlers) routes(mux *http.ServeMux, write func(http.HandlerFunc) http.Handler) {
	mux.Handle("POST /a/{id}/reminders", write(h.add))
	mux.Handle("POST /reminders/{rid}", write(h.change))
	mux.Handle("POST /reminders/{rid}/delete", write(h.remove))
}

func reminderTime(r *http.Request) (time.Time, error) {
	at, err := time.Parse(time.RFC3339, r.PostFormValue("at"))
	if err != nil {
		return at, i18n.Wrap(pages.ErrInvalid, "giờ nhắc không hợp lệ")
	}
	return at, nil
}

func (h reminderHandlers) done(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, notify.ErrNoReminder):
		h.fail(w, r, i18n.Wrap(pages.ErrInvalid, "lời nhắc này đã được gửi hoặc đã xoá"))
	case err != nil:
		h.fail(w, r, err)
	case r.Header.Get("X-Requested-With") == "fetch":
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Redirect(w, r, remindersPath, http.StatusSeeOther)
	}
}

func (h reminderHandlers) add(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	at, err := reminderTime(r)
	if err == nil {
		_, err = h.d.Notify.AddReminder(r.Context(), h.d.Pages, u.ID,
			notify.Reminder{PageID: r.PathValue("id"), Ref: r.PostFormValue("ref"), Note: r.PostFormValue("note"), At: at})
	}
	h.done(w, r, err)
}

func (h reminderHandlers) change(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := pathID(r, "rid")
	var at time.Time
	if err == nil {
		at, err = reminderTime(r)
	}
	if err == nil {
		note := r.PostFormValue("note")
		err = h.d.Notify.SetReminder(r.Context(), u.ID, id, &at, &note)
	}
	h.done(w, r, err)
}

func (h reminderHandlers) remove(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := pathID(r, "rid")
	if err == nil {
		err = h.d.Notify.DeleteReminder(r.Context(), u.ID, id)
	}
	h.done(w, r, err)
}
