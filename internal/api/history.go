package api

import (
	"errors"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/pages"
)

func liveFail(err error) (int, any, error) {
	switch {
	case errors.Is(err, live.ErrNotLive):
		return 0, nil, pages.ErrNotFound
	case errors.Is(err, live.ErrRate):
		return http.StatusTooManyRequests, map[string]string{"error": err.Error()}, nil
	case errors.Is(err, pages.ErrLocked):
		return 0, nil, err
	case errors.As(err, new(*live.RefusedError)):
		return http.StatusConflict, map[string]string{"error": err.Error()}, nil
	case errors.Is(err, live.ErrLimit):
		return http.StatusRequestEntityTooLarge, map[string]string{"error": err.Error()}, nil
	}
	return 0, nil, err
}

func (a api) liveHistory(r *http.Request, u auth.User) (int, any, error) {
	snaps, err := a.d.Live.History(r.Context(), u.ID, r.PathValue("id"))
	if err != nil {
		return liveFail(err)
	}
	return http.StatusOK, map[string]any{"snapshots": snaps}, nil
}

func (a api) liveRestore(r *http.Request, u auth.User) (int, any, error) {
	sid, err := strconv.ParseInt(r.PathValue("sid"), 10, 64)
	if err != nil {
		return 0, nil, pages.ErrNotFound
	}
	var in struct {
		Confirm string `json:"confirm"`
	}
	if r.ContentLength != 0 {
		if err := readJSON(r, &in); err != nil {
			return 0, nil, err
		}
	}
	if err := dashboard.ConfirmChange(r.Context(), a.d.Live, a.d.Pages, u, r.PathValue("id"), in.Confirm, dashboard.RestoredFrom(r.Context(), a.d.Live, u, sid)); err != nil {
		return liveFail(err)
	}
	done, err := a.d.Live.Restore(r.Context(), u.ID, r.PathValue("id"), sid)
	if err != nil {
		return liveFail(err)
	}
	out := map[string]any{"seq": done.Seq}
	if len(done.Kept) > 0 {
		out["kept_polls"] = done.Kept
	}
	return http.StatusOK, out, nil
}
