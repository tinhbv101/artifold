package web

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"teampages/internal/i18n"
	"teampages/internal/live"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
	"teampages/internal/workload"
)

func (e testEnv) taskBoard(t *testing.T, c client, title string, cards ...string) string {
	t.Helper()
	ctx := context.Background()
	p, err := e.ps.Create(ctx, c.user, title, templates.Shell(tasks.Kind.Name, title, []byte(`{"columns":[{"title":"Cần làm"}]}`)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.live.Update(ctx, c.user.ID, p.ID, tasks.Kind.Name, len(cards), func(int64, []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for i, k := range cards {
			ops = append(ops, live.Op{Op: "set", Coll: "cards", ID: fmt.Sprint("k", i), Data: []byte(fmt.Sprintf(`{"column":"col1","at":"a%d",%s}`, i, k))})
		}
		return ops, nil
	}); err != nil {
		t.Fatal(err)
	}
	return p.ID
}

var cellLink = regexp.MustCompile(`href="(/workload\?[^"]*#cards)"[^>]* aria-label="([^"]*)"`)

func TestWorkloadPage(t *testing.T) {
	e := newTestEnv(t)
	ann, bob := e.login(t, "ann@x.com"), e.login(t, "bob@x.com")
	id := e.taskBoard(t, ann, "Dự án <b>",
		fmt.Sprintf(`"title":"Việc <i>","due":"2020-01-01","estimate":41.5,"assignees":[%d]`, ann.user.ID),
		fmt.Sprintf(`"title":"Thiếu hạn","estimate":1,"assignees":[%d]`, ann.user.ID))
	body := ann.get("/workload").Body.String()
	for _, want := range []string{"<caption", `scope="col"`, `scope="row"`, `tabindex="0"`, "Dự án &lt;b&gt;", "chỉ tính các bảng việc bạn mở được", "quá 1,5", "trễ 41,5",
		"Thiếu hạn", "chưa có hạn chót", `name="hours"`, `value="40"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	if strings.Contains(body, "<b>") || strings.Contains(body, "<i>") || strings.Contains(body, `<select name="person" required`) {
		t.Error("raw titles, or an administrator's form for a member")
	}
	links := cellLink.FindAllStringSubmatch(body, -1)
	if len(links) != 1 || !strings.Contains(links[0][2], "41,5 giờ") || !strings.Contains(links[0][2], "quá 1,5 giờ") {
		t.Fatalf("cells = %q", links)
	}
	cell := html.UnescapeString(strings.TrimSuffix(links[0][1], "#cards"))
	if body = ann.get(cell).Body.String(); !strings.Contains(body, `href="/a/`+id+`#card=k0"`) || !strings.Contains(body, "Việc &lt;i&gt;") || !strings.Contains(body, `aria-current="true"`) {
		t.Error("the cell does not list its card")
	}
	if body = bob.get(cell).Body.String(); strings.Contains(body, "Dự án") || strings.Contains(body, "Thiếu hạn") {
		t.Error("bob sees a board that is not his")
	}
	if w := bob.get("/workload?board=" + id); w.Code != http.StatusNotFound {
		t.Errorf("closed board = %d", w.Code)
	}
	if !strings.Contains(ann.get("/").Body.String(), `href="/workload"`) {
		t.Error("no menu link")
	}
	if err := e.store.SetLang(context.Background(), ann.user.ID, i18n.EN); err != nil {
		t.Fatal(err)
	}
	if body = ann.get("/workload").Body.String(); !strings.Contains(body, "over 1.5") || strings.Contains(body, "Khối lượng") {
		t.Error("English page")
	}
}

func TestWorkloadSaysWhenOnlySomeBoardsCount(t *testing.T) {
	texts := map[string]string{i18n.VI: "vẫn có thể quá giờ khi tính đủ", i18n.EN: "may still be over when every board is counted"}
	for lang, note := range texts {
		for name, tc := range map[string]struct {
			view workloadView
			want bool
		}{
			"all boards":    {workloadView{}, false},
			"person filter": {workloadView{Query: workload.Query{Person: "1"}}, false},
			"board filter":  {workloadView{Query: workload.Query{Board: "b"}}, true},
			"partial":       {workloadView{View: workload.View{Partial: true}}, true},
		} {
			w := httptest.NewRecorder()
			render(w, "workload", "content", http.StatusOK, viewData{Lang: lang, Workload: &tc.view})
			body := w.Body.String()
			if !strings.Contains(body, `id="hours-title"`) || strings.Contains(body, note) != tc.want {
				t.Errorf("%s, %s: note shown = %v, want %v", lang, name, !tc.want, tc.want)
			}
		}
	}
}

func TestWorkloadHoursForm(t *testing.T) {
	e := newTestEnv(t)
	admin, ann, bob := e.login(t, "admin@example.com"), e.login(t, "ann@x.com"), e.login(t, "bob@x.com")
	set := func(c client, who client, hours string) int {
		return c.form("/workload/hours", url.Values{"person": {fmt.Sprint(who.user.ID)}, "hours": {hours}}).Code
	}
	mine := func(c client) string {
		m := regexp.MustCompile(`id="my-hours"[^>]* value="([^"]*)"`).FindStringSubmatch(c.get("/workload").Body.String())
		if m == nil {
			t.Fatal("no field for own hours")
		}
		return m[1]
	}
	if c := ann.form("/workload/hours", url.Values{"hours": {"32.5"}}).Code; c != http.StatusSeeOther || mine(ann) != "32.5" {
		t.Errorf("own hours = %d %s", c, mine(ann))
	}
	if c := set(bob, ann, "1"); c != http.StatusForbidden || mine(ann) != "32.5" {
		t.Errorf("another member's hours = %d", c)
	}
	if c := set(admin, ann, "0"); c != http.StatusSeeOther || mine(ann) != "0" {
		t.Errorf("administrator = %d %s", c, mine(ann))
	}
	for _, bad := range []string{"x", "-1", "200", "1.1", "NaN"} {
		if c := set(ann, ann, bad); c != http.StatusBadRequest {
			t.Errorf("%q hours = %d", bad, c)
		}
	}
	if c := set(ann, ann, ""); c != http.StatusSeeOther || mine(ann) != "40" {
		t.Errorf("cleared = %d %s", c, mine(ann))
	}
	if err := e.store.SetLang(context.Background(), ann.user.ID, i18n.EN); err != nil {
		t.Fatal(err)
	}
	if w := ann.form("/workload/hours", url.Values{"hours": {"1.1"}}); !strings.Contains(w.Body.String(), "weekly hours go from 0 to 168") {
		t.Errorf("English refusal = %s", w.Body)
	}
	if body := admin.get("/workload").Body.String(); !strings.Contains(body, "bob@x.com") {
		t.Error("the administrator cannot choose a member")
	}
	if w := ann.do(http.MethodPost, "/workload/hours", strings.NewReader("hours=1"), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("without csrf = %d", w.Code)
	}
}

func TestWorkloadIsClosedToGuests(t *testing.T) {
	e := newTestEnv(t)
	ann := e.login(t, "ann@x.com")
	id := e.taskBoard(t, ann, "Bảng", `"title":"Việc"`)
	if err := e.ps.SetTeamAccess(context.Background(), ann.user, id, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`INSERT INTO page_guests(page_id, email, role, invited_by, created_at, expires_at) VALUES (?, 'g@y.com', 'view', ?, 1, 9999999999)`, id, ann.user.ID); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "g@y.com")
	if w := guest.get("/workload"); w.Code != http.StatusNotFound {
		t.Errorf("page = %d", w.Code)
	}
	if w := guest.form("/workload/hours", url.Values{"hours": {"1"}}); w.Code != http.StatusNotFound {
		t.Errorf("hours = %d", w.Code)
	}
	if body := guest.get("/").Body.String(); strings.Contains(body, `href="/workload"`) {
		t.Error("a guest sees the menu link")
	}
}
