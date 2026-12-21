package webhooks

import (
	"context"
	"database/sql"
	"errors"

	"teampages/internal/events"
	"teampages/internal/pages"
)

// SendAutomation queues ev for subscription id, which owner must own, with the usual signing, retries, URL re-check
// and delivery log; it returns once queued, and the outcome shows in the subscription's delivery log.
func (s *Service) SendAutomation(ctx context.Context, owner, id int64, ev events.Event) error {
	var sub subscriber
	err := s.d.DB.QueryRowContext(ctx, `SELECT id, owner_id, COALESCE(workspace_id, 0), url, secret FROM webhooks_out WHERE id = ? AND owner_id = ?`,
		id, owner).Scan(&sub.id, &sub.owner, &sub.ws, &sub.url, &sub.sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return pages.ErrNotFound
	}
	if err != nil {
		return err
	}
	return s.queueDelivery(ctx, sub, ev)
}
