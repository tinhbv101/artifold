package main

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"teampages/internal/ai"
	"teampages/internal/config"
	"teampages/internal/live"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
	"teampages/internal/search"
	"teampages/internal/semantic"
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

// newSemantic builds the per-member meaning index; every page is re-checked through pages.Access before its text is sent or shown.
func newSemantic(d *sql.DB, assistant *ai.Service, ps *pages.Service, render search.Render) *semantic.Service {
	access := func(ctx context.Context, uid int64, id string) (bool, error) {
		_, err := ps.Access(ctx, uid, id)
		if errors.Is(err, pages.ErrNotFound) || errors.Is(err, pages.ErrForbidden) {
			return false, nil
		}
		return err == nil, err
	}
	return semantic.New(d, assistant, access, render, time.Now)
}

// docBlockLocator finds the live doc block that holds an excerpt's first distinctive line (not the page title), for
// block-level citations.
func docBlockLocator(ps *pages.Service, ls *live.Store) func(ctx context.Context, pageID, excerpt string) (string, bool) {
	return func(ctx context.Context, pageID, excerpt string) (string, bool) {
		d, err := ps.IndexDoc(ctx, pageID)
		if err != nil || d.LiveKind != doc.Kind.Name {
			return "", false
		}
		_, recs, err := ls.Snapshot(ctx, pageID)
		if err != nil {
			return "", false
		}
		blocks := doc.Load(recs).Blocks()
		for _, line := range strings.Split(excerpt, "\n") {
			probe := []rune(strings.TrimSpace(line))
			if len(probe) < 8 || string(probe) == d.Title {
				continue
			}
			want := string(probe[:min(len(probe), 60)])
			for _, b := range blocks {
				if strings.Contains(doc.PlainText(doc.BaseRuns(b.Runs)), want) {
					return b.ID, true
				}
			}
		}
		return "", false
	}
}
