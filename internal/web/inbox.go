package web

import (
	"errors"
	"net/http"
	"strconv"
	"teampages/internal/i18n"
	"time"

	"teampages/internal/auth"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

const myThreadsLimit = 100

type threadItem struct {
	notify.Thread
	Href string
}

func (h pageHandlers) snooze(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id, err := strconv.ParseInt(r.PathValue("nid"), 10, 64)
	if err != nil {
		h.fail(w, r, pages.ErrNotFound)
		return
	}
	until, err := notify.SnoozeUntil(r.PostFormValue("preset"), time.Now())
	if err != nil {
		h.fail(w, r, i18n.Wrap(pages.ErrInvalid, "thời gian hoãn không hợp lệ"))
		return
	}
	err = h.d.Notify.Snooze(r.Context(), u.ID, id, until)
	if errors.Is(err, notify.ErrNoNote) {
		err = pages.ErrNotFound
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/activity", http.StatusSeeOther)
}

func (h pageHandlers) setWatch(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	id := r.PathValue("id")
	if _, err := h.d.Pages.Access(r.Context(), u.ID, id); err != nil {
		h.fail(w, r, err)
		return
	}
	err := h.d.Notify.SetWatch(r.Context(), u.ID, id, r.PostFormValue("mode"))
	if errors.Is(err, notify.ErrBadWatch) {
		err = i18n.Wrap(pages.ErrInvalid, "chế độ theo dõi không hợp lệ")
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	back := "/a/" + id
	if r.PostFormValue("back") == "activity" {
		back = "/activity"
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (h pageHandlers) myThreads(w http.ResponseWriter, r *http.Request) {
	u, _ := auth.UserFrom(r.Context())
	list, err := h.d.Notify.MyThreads(r.Context(), h.d.Pages, u.ID, myThreadsLimit)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.data(r, "common.my_feedback")
	v.Threads = make([]threadItem, 0, len(list))
	for _, t := range list {
		v.Threads = append(v.Threads, threadItem{t, activityHref(notify.Item{Note: notify.Note{PageID: t.PageID, Ref: t.Ref}})})
	}
	w.Header().Set("Cache-Control", "no-store")
	render(w, "threads", "layout", http.StatusOK, v)
}
