package workload

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/pages"
)

func (e *env) logged(u auth.User, board, day string, hours Hours) {
	e.t.Helper()
	_, err := e.db.Exec(`INSERT INTO time_log(id, user_id, page_id, card_id, day, hours, created_at) VALUES (hex(randomblob(8)), ?, NULLIF(?, ''), 'k0', ?, ?, 1)`, u.ID, board, day, int64(hours))
	e.check(err)
}

func actual(v View) string {
	var out []string
	for _, r := range v.Rows {
		line := r.Name + ":"
		for _, c := range r.Cells {
			line += " " + c.Logged.String()
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func TestLoggedHoursShowForOwnBoardsAndTheOwnRowOnly(t *testing.T) {
	e := newEnv(t)
	an, binh, chi, admin := e.user("an@example.com", "An"), e.user("binh@example.com", "Bình"), e.user("chi@example.com", "Chi"), e.user("admin@example.com", "Quản trị")
	admin.IsAdmin = true
	mine, theirs := e.board(an, "Của An"), e.board(binh, "Của Bình")
	for _, u := range []auth.User{binh, chi, admin} {
		e.check(e.ps.SetShare(ctx, an, mine, u.Email, pages.RoleEdit))
	}
	for _, u := range []auth.User{an, chi, admin} {
		e.check(e.ps.SetShare(ctx, binh, theirs, u.Email, pages.RoleEdit))
	}
	e.add(an, mine, card("Việc", "col1", `"due":"2026-12-25","estimate":4`, binh))
	users := []auth.User{admin, chi}
	var before []View
	for _, u := range users {
		before = append(before, e.view(u, Query{}))
	}
	e.logged(binh, mine, "2026-12-21", 150)
	e.logged(binh, mine, "2026-12-27", 25)
	e.logged(binh, theirs, "2026-12-28", 300)
	e.logged(binh, "", "2027-01-31", 50)
	e.logged(binh, mine, "2027-02-01", 2400)
	e.logged(binh, mine, "2026-12-20", 2400)
	e.logged(an, theirs, "2026-12-23", 75)
	for i, u := range users {
		if after := e.view(u, Query{}); !reflect.DeepEqual(after, before[i]) {
			t.Errorf("%s notices it:\n%+v\n%+v", u.Name, before[i], after)
		}
	}
	expect(t, "An", actual(e.view(an, Query{})), "An: 0.75 0 0 0 0 0\nBình: 1.75 0 0 0 0 0")
	expect(t, "Bình", actual(e.view(binh, Query{})), "An: 0.75 0 0 0 0 0\nBình: 1.75 3 0 0 0 0.5")
	expect(t, "one board", actual(e.view(binh, Query{Board: mine})), "Bình: 1.75 0 0 0 0 0")
	expect(t, "one person", actual(e.view(an, Query{Person: fmt.Sprint(an.ID)})), "An: 0.75 0 0 0 0 0")
	e.check(e.ps.Delete(ctx, an, mine))
	expect(t, "a board in the trash", actual(e.view(an, Query{})), "An: 0.75 0 0 0 0 0")
}
