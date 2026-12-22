package main

import (
	"context"
	"net/http"
	"testing"

	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func TestForgeAndLibraryRefuseAPageWithItsAuthorsScript(t *testing.T) {
	e := newClaimEnv(t)
	mal, _ := e.user(t, "mal@example.com")
	vic, vicSess := e.user(t, "vic@example.com")
	for _, pure := range []bool{false, true} {
		open := func(kind string) (frame, lt string) {
			files := templates.Shell(kind, "Trang", nil)
			if !pure {
				files = scripted(files)
			}
			p := e.page(t, mal, "Trang", files...)
			if err := e.a.pages.SetShare(context.Background(), mal, p.ID, vic.Email, pages.RoleEdit); err != nil {
				t.Fatal(err)
			}
			frame = e.frameToken(t, vicSess, p.ID)
			_, h := e.hello(t, frame, "stream")
			return frame, h["liveToken"].(string)
		}
		check := func(tok, method, route, body string) {
			t.Helper()
			status, _ := e.call(t, contentHost, method, "/t/"+tok+"/_live/"+route, "", body)
			if (status == http.StatusForbidden) == pure {
				t.Errorf("pure=%v: %s %s = %d", pure, method, route, status)
			}
		}
		frame, lt := open(tasks.Kind.Name)
		for _, tok := range []string{frame, lt} {
			check(tok, "GET", "forge", "")
			check(tok, "POST", "forge", `{"card":"c1"}`)
		}
		_, lt = open(live.Board.Name)
		check(lt, "GET", "library", "")
		check(lt, "GET", "library/item?id=1", "")
		check(lt, "POST", "library", `{}`)
		check(lt, "POST", "library/delete", `{"id":1}`)
	}
}
