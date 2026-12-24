package api

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
)

func TestPagesSayWhenTheyMayBeOutdated(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.signIn("owner@example.com")
	me, err := e.store.UserByID(ctx, owner.id)
	if err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Cũ", "Mới"} {
		p, err := e.ps.Create(ctx, me, title, []pages.File{{Path: "index.html", Data: []byte("x")}})
		if err != nil {
			t.Fatal(err)
		}
		if title == "Cũ" {
			if err := e.ps.SetFreshness(ctx, me, p.ID, pages.FreshnessPlan{Person: me.Email, Day: time.Now().Format(time.DateOnly)}); err != nil {
				t.Fatal(err)
			}
		}
	}
	if body := owner.do(http.MethodGet, "/api/v1/pages", nil).Body.String(); strings.Count(body, `"outdated":true`) != 1 || strings.Count(body, `"outdated"`) != 1 {
		t.Errorf("list = %s", body)
	}
	if body := owner.do(http.MethodGet, "/api/v1/pages?outdated=1", nil).Body.String(); !strings.Contains(body, "Cũ") || strings.Contains(body, "Mới") {
		t.Errorf("filtered = %s", body)
	}
	if w := owner.do(http.MethodGet, "/api/v1/pages?outdated=maybe", nil); w.Code != http.StatusBadRequest {
		t.Errorf("a bad value = %d", w.Code)
	}
}
