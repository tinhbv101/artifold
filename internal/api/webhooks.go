package api

import (
	"context"
	"net/http"
	"strconv"

	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/pages"
	"teampages/internal/webhooks"
)

func (a api) webhookRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/webhooks", j(a.listWebhooks))
	mux.Handle("POST /api/v1/webhooks/incoming", j(a.createIncoming))
	mux.Handle("DELETE /api/v1/webhooks/incoming/{hid}", j(a.hookAction(a.d.Webhooks.DeleteIncoming)))
	mux.Handle("POST /api/v1/webhooks/incoming/{hid}/resume", j(a.hookAction(a.d.Webhooks.ResumeIncoming)))
	mux.Handle("POST /api/v1/webhooks/incoming/{hid}/rotate", j(a.rotateIncoming))
	mux.Handle("GET /api/v1/webhooks/incoming/{hid}/deliveries", j(a.deliveries("in")))
	mux.Handle("POST /api/v1/webhooks/outgoing", j(a.createOutgoing))
	mux.Handle("DELETE /api/v1/webhooks/outgoing/{hid}", j(a.hookAction(a.d.Webhooks.DeleteOutgoing)))
	mux.Handle("GET /api/v1/webhooks/outgoing/{hid}/deliveries", j(a.deliveries("out")))
}

func (a api) calendarRoutes(mux *http.ServeMux, j func(handler) http.Handler) {
	mux.Handle("GET /api/v1/calendar", j(a.calendarFeed))
	mux.Handle("PUT /api/v1/calendar", j(a.setCalendar))
	mux.Handle("POST /api/v1/calendar/rotate", j(a.rotateCalendar))
	mux.Handle("DELETE /api/v1/calendar", j(func(r *http.Request, u auth.User) (int, any, error) {
		return http.StatusNoContent, nil, a.d.Calendar.Revoke(r.Context(), u.ID)
	}))
}

func hookID(r *http.Request) (int64, error) {
	id, err := strconv.ParseInt(r.PathValue("hid"), 10, 64)
	if err != nil {
		return 0, pages.ErrNotFound
	}
	return id, nil
}

func (a api) listWebhooks(r *http.Request, u auth.User) (int, any, error) {
	in, err := a.d.Webhooks.ListIncoming(r.Context(), u.ID)
	if err != nil {
		return 0, nil, err
	}
	out, err := a.d.Webhooks.ListOutgoing(r.Context(), u.ID)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]any{"incoming": in, "outgoing": out, "events": events.Types}, nil
}

func (a api) createIncoming(r *http.Request, u auth.User) (int, any, error) {
	var body struct {
		PageID  string           `json:"page_id"`
		Name    string           `json:"name"`
		Mapping webhooks.Mapping `json:"mapping"`
	}
	if err := readJSON(r, &body); err != nil {
		return 0, nil, err
	}
	in, tok, err := a.d.Webhooks.CreateIncoming(r.Context(), u, body.PageID, body.Name, body.Mapping)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, map[string]any{"hook": in, "url": a.d.Webhooks.IncomingURL(tok)}, nil
}

func (a api) rotateIncoming(r *http.Request, u auth.User) (int, any, error) {
	id, err := hookID(r)
	if err != nil {
		return 0, nil, err
	}
	tok, err := a.d.Webhooks.RotateIncoming(r.Context(), u.ID, id)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]string{"url": a.d.Webhooks.IncomingURL(tok)}, nil
}

func (a api) hookAction(do func(ctx context.Context, uid, id int64) error) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		id, err := hookID(r)
		if err == nil {
			err = do(r.Context(), u.ID, id)
		}
		return http.StatusNoContent, nil, err
	}
}

func (a api) deliveries(kind string) handler {
	return func(r *http.Request, u auth.User) (int, any, error) {
		id, err := hookID(r)
		if err != nil {
			return 0, nil, err
		}
		list, err := a.d.Webhooks.Deliveries(r.Context(), u.ID, kind, id)
		return http.StatusOK, list, err
	}
}

func (a api) createOutgoing(r *http.Request, u auth.User) (int, any, error) {
	var body struct {
		PageID      string   `json:"page_id"`
		WorkspaceID int64    `json:"workspace_id"`
		URL         string   `json:"url"`
		Events      []string `json:"events"`
	}
	if err := readJSON(r, &body); err != nil {
		return 0, nil, err
	}
	sub, secret, err := a.d.Webhooks.CreateOutgoing(r.Context(), u, body.PageID, body.WorkspaceID, body.URL, body.Events)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusCreated, map[string]any{"subscription": sub, "secret": secret}, nil
}

func (a api) calendarFeed(r *http.Request, u auth.User) (int, any, error) {
	f, err := a.d.Calendar.Feed(r.Context(), u.ID)
	return http.StatusOK, f, err
}

func (a api) setCalendar(r *http.Request, u auth.User) (int, any, error) {
	var body struct {
		PinnedBoards bool `json:"pinned_boards"`
	}
	if err := readJSON(r, &body); err != nil {
		return 0, nil, err
	}
	if err := a.d.Calendar.SetPinned(r.Context(), u.ID, body.PinnedBoards); err != nil {
		return 0, nil, err
	}
	return a.calendarFeed(r, u)
}

func (a api) rotateCalendar(r *http.Request, u auth.User) (int, any, error) {
	tok, err := a.d.Calendar.Rotate(r.Context(), u.ID)
	if err != nil {
		return 0, nil, err
	}
	return http.StatusOK, map[string]string{"url": a.d.Calendar.URL(tok)}, nil
}
