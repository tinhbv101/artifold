package main

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"teampages/internal/db"
	"teampages/internal/goals"
	"teampages/internal/notify"
)

func TestTheGoalJobKeepsOneNumberADay(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	an, _ := e.user(t, "an@example.com")
	d, err := db.Open(filepath.Join(e.cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	now := time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)
	e.a.goals = goals.New(goals.Deps{DB: d, Pages: e.a.pages, Live: e.a.liveSrv, Notify: e.a.notify, AdminEmail: e.cfg.AdminEmail, Now: func() time.Time { return now },
		Audit: func(context.Context, int64, string, string, map[string]any) {}, Push: func([]notify.Note) {}})
	value := 5.0
	g, err := e.a.goals.Create(ctx, an, goals.Input{Title: "T", Quarter: "2027-Q1", Results: []goals.ResultInput{{Title: "R", Target: 10, Value: &value}}})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		now = now.AddDate(0, 0, 1)
		runGoals(ctx, e.a)
		runGoals(ctx, e.a)
	}
	if g, err = e.a.goals.Get(ctx, an, g.ID); err != nil || len(g.Results[0].Points) != 3 {
		t.Errorf("after two days = %+v %v", g.Results, err)
	}
}
