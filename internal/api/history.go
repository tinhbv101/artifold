package api

import (
	"errors"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/pages"
)

func liveFail(err error) (int, any, error) {
	switch {
	case errors.Is(err, live.ErrNotLive):
		return 0, nil, pages.ErrNotFound
	case errors.Is(err, live.ErrRate):
		return http.StatusTooManyRequests, map[string]string{"error": err.Error()}, nil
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
	seq, err := a.d.Live.Restore(r.Context(), u.ID, r.PathValue("id"), sid)
	if err != nil {
		return liveFail(err)
	}
	return http.StatusOK, map[string]int64{"seq": seq}, nil
}
