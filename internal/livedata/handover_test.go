package livedata

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func handTo(t *testing.T, e *env, from, to auth.User, id string) {
	t.Helper()
	req := pages.HandoverRequest{IDs: []string{id}, To: to.Email, Keep: pages.RoleEdit}
	h, err := e.ps.PlanHandover(context.Background(), from, req)
	if err != nil {
		t.Fatal(err)
	}
	req.Confirm = h.Hash
	if _, err := e.ps.HandOver(context.Background(), from, req); err != nil {
		t.Fatal(err)
	}
}

func TestNotionDataStopsAtAHandover(t *testing.T) {
	e := newEnv(t)
	owner, id := e.ownerWithSource(t)
	heir := e.user(t, "heir@example.com")
	e.connect(t, heir)
	if rec := e.get(id, "tasks"); rec.Code != http.StatusOK {
		t.Fatalf("before: %d", rec.Code)
	}
	asked := e.fake.queries.Load()
	handTo(t, e, owner, heir, id)
	for _, when := range []string{"after", "handed back"} {
		if rec := e.get(id, "tasks"); rec.Code != http.StatusNotFound || e.fake.queries.Load() != asked {
			t.Errorf("%s: %d, %d more questions to Notion", when, rec.Code, e.fake.queries.Load()-asked)
		}
		if when == "after" {
			handTo(t, e, heir, owner, id)
		}
	}
}

func TestASourceTheOldOwnerIsStillAddingDoesNotLand(t *testing.T) {
	for name, add := range map[string]func(*env, auth.User, string) error{
		"one": func(e *env, u auth.User, id string) error {
			_, err := e.svc.AddSource(context.Background(), u, id, SourceInput{Name: "late", Notion: dsA})
			return err
		},
		"list": func(e *env, u auth.User, id string) error {
			_, err := e.svc.SetSources(context.Background(), u, id, []SourceInput{{Name: "late", Notion: dsA}})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			owner, id := e.ownerWithSource(t)
			heir := e.user(t, "heir@example.com")
			e.connect(t, heir)
			e.fake.onResolve = func() { handTo(t, e, owner, heir, id) }
			if err := add(e, owner, id); !errors.Is(err, pages.ErrForbidden) {
				t.Errorf("err = %v", err)
			}
			var n int
			if err := e.db.QueryRow(`SELECT count(*) FROM page_data_sources`).Scan(&n); err != nil || n != 0 {
				t.Errorf("%d sources on the new owner's page, %v", n, err)
			}
		})
	}
}

func TestALateRemovalByTheOldOwnerDoesNotLand(t *testing.T) {
	for queriesBefore := range 8 {
		e := newEnv(t)
		owner, id := e.ownerWithSource(t)
		heir := e.user(t, "heir@example.com")
		hold := func() *sql.Tx {
			tx, err := e.db.Begin()
			if err != nil {
				t.Fatal(err)
			}
			return tx
		}
		queued := func(run func()) {
			before := e.db.Stats().WaitCount
			go run()
			for deadline := time.Now().Add(100 * time.Millisecond); e.db.Stats().WaitCount == before && time.Now().Before(deadline); {
				time.Sleep(50 * time.Microsecond)
			}
		}
		removed, atMove := make(chan error, 1), make(chan int, 1)
		held := hold()
		queued(func() { removed <- e.svc.RemoveSource(context.Background(), owner, id, "tasks") })
		for range queriesBefore {
			next := make(chan *sql.Tx, 1)
			queued(func() { next <- hold() })
			waits := e.db.Stats().WaitCount
			_ = held.Rollback()
			held = <-next
			for deadline := time.Now().Add(100 * time.Millisecond); e.db.Stats().WaitCount == waits && time.Now().Before(deadline); {
				time.Sleep(50 * time.Microsecond)
			}
		}
		queued(func() {
			tx, n := hold(), 0
			defer func() { atMove <- n }()
			_ = tx.QueryRow(`SELECT count(*) FROM page_data_sources`).Scan(&n)
			_, _ = tx.Exec(`UPDATE pages SET owner_id = ? WHERE id = ?`, heir.ID, id)
			_ = tx.Commit()
		})
		_ = held.Rollback()
		err, before := <-removed, <-atMove
		var left int
		if err := e.db.QueryRow(`SELECT count(*) FROM page_data_sources`).Scan(&left); err != nil {
			t.Fatal(err)
		}
		if left != before || (err == nil) != (left == 0) {
			t.Errorf("handed over after %d queries: %d sources then, %d now, %v", queriesBefore, before, left, err)
		}
	}
}
