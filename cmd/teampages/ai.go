package main

import (
	"context"
	"database/sql"
	"time"

	"teampages/internal/ai"
	"teampages/internal/config"
	"teampages/internal/pages"
	"teampages/internal/search"
)

// newAI builds the assistant; page text comes from the search renderer, which has no access check, so callers authorize first.
func newAI(cfg config.Config, d *sql.DB, s ai.Sealer, render search.Render) *ai.Service {
	text := func(ctx context.Context, id string) (string, string, error) {
		title, body, ok, err := render(ctx, id)
		if err == nil && !ok {
			err = pages.ErrNotFound
		}
		return title, body, err
	}
	return ai.NewService(ai.NewStore(d, s, time.Now), ai.Guard{AllowPrivate: cfg.AIAllowPrivate}, text, time.Now)
}
