package channels

import (
	"context"

	"teampages/internal/pages"
)

// Post sends text to channel id now, escaped for Slack, as an automation action; callers check who may use the channel.
func (s *Service) Post(ctx context.Context, id int64, text string) error {
	if id <= 0 {
		return pages.ErrNotFound
	}
	targets, err := s.load(ctx, id, true)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		return pages.ErrNotFound
	}
	t := targets[0]
	if t.Kind == KindSlack {
		text = slackEscape.Replace(text)
	}
	return s.post(ctx, t, text)
}
