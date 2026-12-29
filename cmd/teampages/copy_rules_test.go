package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/events"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

var copiedTables = map[string]string{
	"pages": "the new page", "page_versions": "version 1 of the new page", "live_stores": "made with the records", "live_records": "by the rules of the kind",
	"doc_tasks": "made from the copied blocks", "doc_task_pages": "made from the copied blocks", "doc_decisions": "made from the copied blocks", "doc_decision_pages": "made from the copied blocks", "page_refs": "made by the indexer", "page_search": "made by the indexer",
	"form_sheets": "a new form gets its own new sheet", "audit_log": "one entry for the new page", "task_notices": "marks kept tasks as known",
	"semantic_pages": "made by the indexer", "semantic_chunks": "made by the indexer",
	"form_quizzes": "for whoever may edit the source",
}

var leftTables = []string{
	"page_shares", "page_group_shares", "page_guests", "page_links", "page_link_saved", "page_pins", "page_comments", "page_guest_comments",
	"page_data_sources", "live_snapshots", "live_drafts", "live_op_ids", "live_moves", "notifications", "page_tags", "page_visits", "page_watch",
	"review_rounds", "review_reviewers", "read_rounds", "page_freshness", "page_views_user", "page_views_public", "form_flows", "form_requests", "form_files", "form_quiz_results", "form_sent",
	"site_pages", "sites", "webhooks_in", "webhooks_out", "automations", "forge_status", "forge_hooks", "retention_warnings", "attachments", "access_requests",
	"comment_refs", "reminders", "poll_terms", "poll_votes", "poll_cleared", "glossary_terms", "team_events", "time_log", "time_clocks", "goal_results", "path_steps",
}

func TestEveryTableThatPointsToAPageIsCopiedOrLeftOnPurpose(t *testing.T) {
	e := newLockEnv(t)
	all := pointers(e)
	for _, table := range slices.Concat(leftTables, slices.Collect(maps.Keys(copiedTables))) {
		if all[table] == nil {
			t.Errorf("%s does not point to a page", table)
		}
	}
	for table, cols := range all {
		if _, copied := copiedTables[table]; copied == slices.Contains(leftTables, table) {
			t.Errorf("%s (%s) points to a page: say in copiedTables or leftTables what a copy does with it", table, strings.Join(cols, ", "))
		}
	}
}

func (e copyEnv) tryCopy(u auth.User, id string) (pages.Page, error) {
	return e.a.pages.Copy(context.Background(), u, id, pages.CopyInput{Title: "Bản sao"})
}

func (e copyEnv) count(q string, args ...any) int {
	e.Helper()
	var n int
	e.must(e.db.QueryRow(`SELECT count(*) FROM `+q, args...).Scan(&n))
	return n
}

func (e copyEnv) dataDir() string {
	return filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(e.a.pages.FileOnDisk("x", 1, "index.html")))))
}

func (e copyEnv) traces() []string {
	e.Helper()
	var out []string
	for _, d := range []string{"pages", "tmp"} {
		list, err := os.ReadDir(filepath.Join(e.dataDir(), d))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			e.Fatal(err)
		}
		for _, f := range list {
			out = append(out, d+"/"+f.Name())
		}
	}
	for _, table := range []string{"pages", "page_versions", "live_stores", "live_records", "audit_log", "doc_tasks", "task_notices"} {
		out = append(out, fmt.Sprint(table, e.count(table)))
	}
	return out
}

func TestACopyOfAnHTMLPageHasItsFilesAndNothingAround(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	src, err := e.a.pages.Create(ctx, e.owner, "Bảng giá", []pages.File{{Path: "index.html", Data: []byte("cũ " + leak)}})
	e.must(err)
	_, err = e.a.pages.NewVersion(ctx, e.owner, src.ID, 1, []pages.File{{Path: "index.html", Data: []byte("<p>mới</p>")}, {Path: "a/b.css", Data: []byte("p{}")}}, nil)
	e.must(err)
	e.shared(src.ID)
	_, err = e.a.pages.AddComment(ctx, e.owner, src.ID, leak)
	e.must(err)
	_, err = e.a.pages.AddAttachment(ctx, e.owner, src.ID, leak+".pdf", strings.NewReader("%PDF-1.4\n"))
	e.must(err)
	e.exec(`INSERT INTO page_data_sources(page_id, name, data_source_id, title, properties, created_at) VALUES (?, 'viec', ?, ?, '[]', 1)`, src.ID, leak, leak)
	_, err = e.a.pages.EnablePublicLink(ctx, e.owner, src.ID)
	e.must(err)
	e.must(e.a.pages.SetTeamAccess(ctx, e.owner, src.ID, pages.RoleEdit))
	e.must(e.a.pages.Lock(ctx, e.owner, src.ID))

	p := e.copyOf(e.reader, src.ID, false)
	if p.OwnerID != e.reader.ID || p.CurrentVersion != 1 || p.Public || p.Shared || p.LockedAt != nil || p.ParentID != "" || p.FolderID != 0 || p.WorkspaceID != 0 || p.TeamAccess != pages.RoleNone {
		t.Errorf("copy = %+v", p)
	}
	files, err := e.a.pages.ReadFiles(ctx, e.reader, p.ID, 0)
	e.must(err)
	got := map[string]string{}
	for _, f := range files {
		got[f.Path] = string(f.Data)
	}
	if len(got) != 2 || got["index.html"] != "<p>mới</p>" || got["a/b.css"] != "p{}" {
		t.Errorf("files = %v", got)
	}
	if all := e.stored(p.ID); strings.Contains(all, leak) {
		t.Errorf("went along:\n%s", all)
	}
	if _, err := e.a.pages.Get(ctx, e.owner, p.ID); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("the source's owner opens the copy: %v", err)
	}
	var action, details string
	e.must(e.db.QueryRow(`SELECT action, details FROM audit_log WHERE page_id = ?`, p.ID).Scan(&action, &details))
	if action != "copy" || !strings.Contains(details, src.ID) || e.count(`audit_log WHERE page_id = ?`, p.ID) != 1 {
		t.Errorf("audit = %s %s", action, details)
	}
	if n := e.count("notifications WHERE user_id = ? OR page_id = ?", e.owner.ID, p.ID); n != 0 {
		t.Errorf("%d people were told of the copy", n)
	}
}

func TestWhoCopiesWhat(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	src := e.page("", "")
	want := func(name string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
	_, err := e.tryCopy(e.reader, src)
	want("a stranger", err, pages.ErrNotFound)
	guest := e.reader
	guest.External = true
	e.shared(src)
	_, err = e.tryCopy(guest, src)
	want("a guest", err, pages.ErrForbidden)
	_, err = e.a.pages.Copy(ctx, e.reader, src, pages.CopyInput{Title: strings.Repeat("a", 201)})
	want("a long title", err, pages.ErrInvalid)
	e.must(e.a.pages.Delete(ctx, e.owner, src))
	_, err = e.tryCopy(e.owner, src)
	want("a trashed page", err, pages.ErrNotFound)
	src = e.page("", "")
	for err = nil; err == nil; {
		_, err = e.tryCopy(e.owner, src)
	}
	want("one too many a minute", err, pages.ErrTooFast)
}

func TestACopyInAWorkspaceIsPrivate(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	admin, third := mustUser(t, e.a, "admin@example.com"), mustUser(t, e.a, "third@example.com")
	ws, err := e.a.pages.CreateWorkspace(ctx, admin, "Kế toán")
	e.must(err)
	for _, u := range []auth.User{e.owner, e.reader} {
		e.must(e.a.pages.AddWorkspaceMember(ctx, admin, ws.ID, u.ID, 0))
	}
	src := e.page("", "")
	e.exec(`UPDATE pages SET workspace_id = ? WHERE id = ?`, ws.ID, src)
	e.shared(src)
	e.must(e.a.pages.SetShare(ctx, e.owner, src, third.Email, pages.RoleView))
	p := e.copyOf(e.reader, src, false)
	if p.WorkspaceID != ws.ID || p.OwnerID != e.reader.ID {
		t.Errorf("a member's copy = %+v", p)
	}
	for _, u := range []auth.User{e.owner, admin, third} {
		if _, err := e.a.pages.Get(ctx, u, p.ID); !errors.Is(err, pages.ErrNotFound) {
			t.Errorf("%s opens a private copy: %v", u.Email, err)
		}
		list, err := e.a.pages.List(ctx, u, pages.ListFilter{Tab: pages.TabAll, Query: "Bản sao"})
		e.must(err)
		if slices.ContainsFunc(list, func(x pages.Page) bool { return x.ID == p.ID }) {
			t.Errorf("%s finds a private copy", u.Email)
		}
	}
	if p := e.copyOf(third, src, false); p.WorkspaceID != 0 {
		t.Errorf("a copy by someone outside went into the workspace: %+v", p)
	}
}

type meanwhile struct {
	*live.Server
	during func()
	end    error
}

func (m meanwhile) CopyPage(ctx context.Context, u auth.User, src pages.Page, id string, mine bool) (string, func(context.Context, *sql.Tx) error, error) {
	seed, fill, err := m.Server.CopyPage(ctx, u, src, id, mine)
	if m.during != nil {
		m.during()
	}
	return seed, func(ctx context.Context, tx *sql.Tx) error { return errors.Join(fill(ctx, tx), m.end) }, err
}

func TestACopyThatFailsLeavesNothing(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	broken := errors.New("hỏng")
	for name, c := range map[string]struct {
		during func(src string)
		end    error
		quota  int64
		want   error
	}{
		"access taken away": {during: func(src string) { e.must(e.a.pages.RemoveShare(ctx, e.owner, src, e.reader.Email)) }, want: pages.ErrNotFound},
		"trashed":           {during: func(src string) { e.must(e.a.pages.Delete(ctx, e.owner, src)) }, want: pages.ErrNotFound},
		"purged": {during: func(src string) {
			e.must(e.a.pages.Delete(ctx, e.owner, src))
			_, err := e.a.pages.PurgeTrash(ctx, time.Now().Add(time.Hour))
			e.must(err)
		}, want: pages.ErrNotFound},
		"the last step fails": {end: broken, want: broken},
		"over quota":          {quota: 50, want: pages.ErrQuota},
	} {
		t.Run(name, func(t *testing.T) {
			src := e.page(doc.Kind.Name, docSeed)
			e.shared(src)
			e.exec(`DELETE FROM user_quotas`)
			if c.quota > 0 {
				e.exec(`INSERT INTO user_quotas(user_id, max_bytes) VALUES (?, ?)`, e.reader.ID, c.quota)
			}
			var before []string
			e.a.pages.SetLive(meanwhile{e.a.liveSrv, func() {
				if c.during != nil {
					c.during(src)
				}
				before = e.traces()
			}, c.end})
			defer e.a.pages.SetLive(e.a.liveSrv)
			if _, err := e.tryCopy(e.reader, src); !errors.Is(err, c.want) {
				t.Errorf("err = %v, want %v", err, c.want)
			}
			if after := e.traces(); !slices.Equal(before, after) {
				t.Errorf("left\n%v\nover\n%v", after, before)
			}
		})
	}
}

func TestAnEditDuringTheCopyIsNotInItAndDoesNotTearIt(t *testing.T) {
	e := newCopyEnv(t)
	src := e.page(doc.Kind.Name, docSeed)
	set := func(id, s string) live.Op {
		return live.Op{Op: "set", Coll: "blocks", ID: id, Data: json.RawMessage(`{"type":"paragraph","at":"a8","runs":[{"t":"` + s + `"}]}`)}
	}
	write := func(s string) {
		_, err := e.a.liveSrv.Update(context.Background(), e.owner.ID, src, doc.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
			return []live.Op{set("x1", s), set("x2", s)}, nil
		})
		e.must(err)
	}
	write("trước")
	e.a.pages.SetLive(meanwhile{Server: e.a.liveSrv, during: func() {
		write("sau")
	}})
	got := e.records(e.copyOf(e.owner, src, false).ID)
	if !strings.Contains(got["blocks/x1"], "trước") || !strings.Contains(got["blocks/x2"], "trước") {
		t.Errorf("records = %v", got)
	}
}

func TestACopyIsQuiet(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	bus := &events.Bus{}
	var sent []events.Event
	bus.Subscribe(func(ev events.Event) { sent = append(sent, ev) })
	e.a.pages.OnAudit(auditEvents(bus, e.a.audit.Record))
	commits := 0
	tomorrow := time.Now().AddDate(0, 0, 1).Format(tasks.DateLayout)
	for kind, recs := range map[string]map[string]string{
		tasks.Kind.Name: {"columns/c1": `{"at":"a1","title":"Cần làm"}`, "columns/c2": `{"at":"a2","title":"Hoàn tất","done":1}`,
			"cards/k1": `{"column":"c1","at":"a1","title":"A","assignees":[$ME],"due":"` + tomorrow + `"}`,
			"cards/k2": `{"column":"c2","at":"a1","title":"B","assignees":[$ME],"recur":{"every":"daily","interval":1},"due":"2030-01-02"}`},
		doc.Kind.Name:  {"blocks/b1": `{"at":"a1","type":"check","runs":[{"t":"việc"}],"who":$ME,"due":"` + tomorrow + `"}`},
		form.Kind.Name: {"settings/form": `{"title":"Khảo sát"}`, "fields/q1": `{"at":"a1","type":"text","label":"Tên"}`},
	} {
		src := e.page(kind, "")
		e.fill(src, recs)
		e.shared(src)
		e.a.liveSrv.OnCommit(func(_, k string, _ live.Author, _ live.Result) {
			if k == kind {
				commits++
			}
		})
		told := e.count("notifications")
		sent, commits = nil, 0
		p := e.copyOf(e.reader, src, true)
		if len(sent) != 0 || kind != form.Kind.Name && commits != 0 {
			t.Errorf("copying a %s sent %v and %d commits", kind, sent, commits)
		}
		if n := e.count("doc_tasks WHERE page_id = ? AND who = ?", p.ID, e.reader.ID); kind == doc.Kind.Name && n != 1 {
			t.Errorf("%d kept tasks of the copy are indexed", n)
		}
		e.exec(`DELETE FROM live_records WHERE page_id = ?`, src)
		remindDue(ctx, e.a, time.Now())
		recurTasks(ctx, e.a.liveSrv, e.a.pages, p.ID, time.Now())
		if kind == tasks.Kind.Name {
			_, recs, err := e.a.live.Snapshot(ctx, p.ID)
			e.must(err)
			e.a.notifier.TaskAssignees(ctx, p.ID, live.Author{ID: e.owner.ID, Name: "x"}, tasks.Assigned(recs))
			if len(recs) != 4 {
				t.Errorf("the copy grew to %d records", len(recs))
			}
		}
		if n := e.count("notifications"); n != told {
			t.Errorf("copying a %s told %d people", kind, n-told)
		}
	}
}

func TestACopiedFormStartsItsOwnAnswerSheet(t *testing.T) {
	e := newCopyEnv(t)
	src := e.page(form.Kind.Name, "")
	e.shared(src)
	p := e.copyOf(e.reader, src, false)
	var was, is string
	e.must(e.db.QueryRow(`SELECT sheet_id FROM form_sheets WHERE form_id = ?`, src).Scan(&was))
	e.must(e.db.QueryRow(`SELECT sheet_id FROM form_sheets WHERE form_id = ?`, p.ID).Scan(&is))
	var owner int64
	e.must(e.db.QueryRow(`SELECT owner_id FROM pages WHERE id = ?`, is).Scan(&owner))
	if was == is || owner != e.reader.ID {
		t.Errorf("sheets %s and %s, owner %d", was, is, owner)
	}
}

func TestACopiedCardStillNeedsAccessToItsSource(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	secret := e.page(sheet.Kind.Name, "")
	n := 0
	_, err := e.a.liveSrv.Update(ctx, e.owner.ID, secret, sheet.Kind.Name, 10, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return sheet.Expand(sheet.Load(recs), []sheet.A1Op{{Set: "A1", Input: 41}, {Set: "A2", Input: 1}}, func() string { n++; return fmt.Sprint("n", n) })
	})
	e.must(err)
	dash := e.page(dashboard.Kind.Name, "")
	e.fill(dash, map[string]string{"cards/k1": `{"type":"kpi","x":0,"y":0,"w":4,"h":2,"title":"Số","source":{"page":"` + secret + `","kind":"sheet","range":"A1:A2","agg":"sum"},"by":$OWNER}`})
	e.shared(dash)
	p := e.copyOf(e.reader, dash, false)
	svc := dashboard.NewService(e.a.liveSrv, func(string) {}, liveAccess{e.a.pages, e.a.store}.UserName)
	shows := func(id string, uid int64, public bool) bool {
		out, err := svc.Compute(ctx, id, dashboard.Kind.Name, uid, public)
		e.must(err)
		b, err := json.Marshal(out)
		e.must(err)
		return strings.Contains(string(b), "42")
	}
	if !shows(dash, e.owner.ID, false) {
		t.Fatal("the source shows no number, so this proves nothing")
	}
	e.exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES (?, 'settings', 'main', '{"public":1}', 1, 1, 1, 0)`, p.ID)
	if shows(p.ID, e.reader.ID, false) || shows(p.ID, e.reader.ID, true) {
		t.Error("the copy shows data its maker cannot open")
	}
}

func TestACopyOfAPageWithItsOwnScriptGetsNoMoreRights(t *testing.T) {
	e := newCopyEnv(t)
	files := templates.Shell(form.Kind.Name, "Khảo sát", nil)
	files[0].Data = append(files[0].Data, "<script>1</script>"...)
	own, err := e.a.pages.Create(context.Background(), e.owner, "Khảo sát", files)
	e.must(err)
	plain := e.page(form.Kind.Name, "")
	for id, shell := range map[string]bool{own.ID: false, plain: true} {
		e.shared(id)
		p := e.copyOf(e.reader, id, false)
		if got := e.a.pages.ShellVersion(p.ID, 1); got != shell {
			t.Errorf("the copy counts as the app's own page: %v, want %v", got, shell)
		}
	}
}

func TestACopyOfAnEmptiedOrUnopenedPage(t *testing.T) {
	e := newCopyEnv(t)
	emptied := e.page(doc.Kind.Name, docSeed)
	e.fill(emptied, nil)
	p := e.copyOf(e.owner, emptied, false)
	v, err := e.a.liveSrv.View(context.Background(), e.owner.ID, p.ID, doc.Kind.Name)
	e.must(err)
	if v.Seq == 0 || len(v.Records) != 0 {
		t.Errorf("an emptied page came back with %v", v.Records)
	}
	fresh, err := e.a.pages.Create(context.Background(), e.owner, "Mới", templates.Shell(doc.Kind.Name, "Mới", []byte(docSeed)))
	e.must(err)
	p = e.copyOf(e.owner, fresh.ID, false)
	if got := e.records(p.ID); len(got) != 1 {
		t.Errorf("an unopened page was copied as %v", got)
	}
	if n := len(e.records(fresh.ID)); n != 0 {
		t.Errorf("copying wrote %d records to the source", n)
	}
	if _, err := os.Stat(e.a.pages.FileOnDisk(p.ID, 1, doc.Kind.SeedFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the seed file went along: %v", err)
	}
}

func TestTheSameDialogSentAgainMakesNoSecondCopy(t *testing.T) {
	e := newCopyEnv(t)
	ctx := context.Background()
	src := e.page(form.Kind.Name, "")
	e.shared(src)
	send := func(u auth.User, title string) string {
		p, err := e.a.pages.Copy(ctx, u, src, pages.CopyInput{Title: title, Once: "một từ"})
		e.must(err)
		return p.ID
	}
	ids := make([]string, 2)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Go(func() { ids[i] = send(e.owner, "Bản sao") })
	}
	wg.Wait()
	if ids[0] != ids[1] || e.count(`pages WHERE title = 'Bản sao'`) != 1 || e.count(`audit_log WHERE action = 'copy'`) != 1 {
		t.Errorf("the dialog sent twice made %v", ids)
	}
	if again := send(e.owner, "Tên khác"); again == ids[0] {
		t.Error("another name answered with the first copy")
	}
	if theirs := send(e.reader, "Bản sao"); theirs == ids[0] {
		t.Error("someone else got the first copy")
	}
	e.exec(`UPDATE pages SET owner_id = ? WHERE id = ?`, e.reader.ID, ids[0])
	before := e.traces()
	if _, err := e.a.pages.Copy(ctx, e.owner, src, pages.CopyInput{Title: "Bản sao", Once: "một từ"}); !errors.Is(err, pages.ErrNotFound) {
		t.Errorf("a copy that is no longer theirs: %v", err)
	}
	if after := e.traces(); !slices.Equal(before, after) {
		t.Errorf("sending it again changed %v to %v", before, after)
	}
}

func TestCopiesAreMadeOneAtATime(t *testing.T) {
	e := newCopyEnv(t)
	src := e.page(doc.Kind.Name, docSeed)
	var now, most atomic.Int32
	e.a.pages.SetLive(meanwhile{Server: e.a.liveSrv, during: func() {
		most.Store(max(most.Load(), now.Add(1)))
		time.Sleep(20 * time.Millisecond)
		now.Add(-1)
	}})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if _, err := e.tryCopy(e.owner, src); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if most.Load() != 1 {
		t.Errorf("%d copies ran at once", most.Load())
	}
}

func TestTheTextOfACopyIsFound(t *testing.T) {
	e := newCopyEnv(t)
	ctx, stop := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); e.a.search.Run(ctx) }()
	defer wg.Wait()
	defer stop()
	src := e.page(doc.Kind.Name, `{"markdown":"kangaroo"}`)
	p := e.copyOf(e.owner, src, false)
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		list, err := e.a.pages.List(ctx, e.owner, pages.ListFilter{Tab: pages.TabMine, Query: "kangaroo"})
		e.must(err)
		if slices.ContainsFunc(list, func(x pages.Page) bool { return x.ID == p.ID }) {
			return
		}
		if time.Now().After(end) {
			t.Fatal("the text of the copy is not found")
		}
	}
}

func TestCopyOverTheWebTheAPIAndMCP(t *testing.T) {
	e := newCopyEnv(t)
	src := e.page(tasks.Kind.Name, tasksSeed)
	if body := e.web.do(http.MethodGet, "/a/"+src, nil, "").Body.String(); !strings.Contains(body, `hx-get="/a/`+src+`/copy"`) {
		t.Error("the page menu offers no copy")
	}
	if body := e.web.do(http.MethodGet, "/", nil, "").Body.String(); !strings.Contains(body, `hx-get="/a/`+src+`/copy"`) {
		t.Error("the list offers no copy")
	}
	dialog := e.web.do(http.MethodGet, "/a/"+src+"/copy", nil, "").Body.String()
	for _, want := range []string{`value="Bản sao của Trang"`, `name="keep_mine"`, "Tên người được giao", `name="once"`, "data-once"} {
		if !strings.Contains(dialog, want) {
			t.Errorf("the dialog lacks %q:\n%s", want, dialog)
		}
	}
	w := e.web.form("/a/"+src+"/copy", url.Values{"title": {"Bản của tôi"}})
	id := strings.TrimPrefix(w.Header().Get("Location"), "/a/")
	if w.Code != http.StatusSeeOther || id == src || e.count(`pages WHERE id = ? AND title = 'Bản của tôi'`, id) != 1 {
		t.Errorf("web copy = %d %q", w.Code, w.Header())
	}
	if msg := e.api("POST", "/api/v1/pages/"+src+"/copy", `{"keep_mine":true}`); msg != "" {
		t.Errorf("API copy: %s", msg)
	}
	if msg := e.tool("copy", `{"id":"`+src+`","title":"Từ MCP"}`); msg != "" {
		t.Errorf("MCP copy: %s", msg)
	}
	if e.count(`pages WHERE title = 'Bản sao của Trang'`) != 1 || e.count(`pages WHERE title = 'Từ MCP'`) != 1 {
		t.Error("a copy is missing")
	}
	read, _, err := apikey.NewService(e.db, e.a.store, time.Now).CreateScoped(context.Background(), e.owner.ID, "read", apikey.ScopeRead)
	e.must(err)
	for name, key := range map[string]string{"clips": e.clips, "read": read} {
		if msg := answer(bearerCall(t, e.a, appHost, "POST", "/api/v1/pages/"+src+"/copy", key, `{}`)); !strings.HasPrefix(msg, "403") {
			t.Errorf("a %s key copied: %s", name, msg)
		}
	}
}

func TestLargePagesAreCopiedWithoutHoldingOthersUp(t *testing.T) {
	e := newCopyEnv(t)
	many := func(n int, row func(i int) (string, string)) map[string]string {
		out := make(map[string]string, n)
		for i := range n {
			k, v := row(i)
			out[k] = v
		}
		return out
	}
	big := e.page("", "")
	for i := range 500 {
		e.must(os.WriteFile(e.a.pages.FileOnDisk(big, 1, fmt.Sprintf("f%d.txt", i)), []byte(strings.Repeat("x", 20<<10)), 0o644))
	}
	cells := `"c1":{"in":"một ô chữ"},"c2":{"in":12.5},"c3":{"in":"=1+2"}`
	sheetRecs := many(9990, func(i int) (string, string) {
		return fmt.Sprintf("rows/r%d", i), fmt.Sprintf(`{"tab":"t1","at":"%s",%s}`, "a"+fmt.Sprintf("%05d", i)+"V", cells)
	})
	for k, v := range map[string]string{"meta/sheet": `{"v":1,"title":"","tabs":["t1"]}`, "tabs/t1": `{"name":"Chính"}`, "cols/c1": `{"tab":"t1","at":"a1"}`, "cols/c2": `{"tab":"t1","at":"a2"}`, "cols/c3": `{"tab":"t1","at":"a3"}`} {
		sheetRecs[k] = v
	}
	for _, c := range []struct {
		name, id string
		recs     map[string]string
	}{
		{"500 files, 10 MB", big, nil},
		{"2,000 blocks", e.page(doc.Kind.Name, ""), many(2000, func(i int) (string, string) {
			return fmt.Sprintf("blocks/b%d", i), fmt.Sprintf(`{"at":"a%05dV","type":"check","runs":[{"t":"%s"}],"due":"2030-01-02"}`, i, strings.Repeat("chữ ", 40))
		})},
		{"sheet of 9,995 records", e.page(sheet.Kind.Name, ""), sheetRecs},
		{"database of 9,000 rows", e.page(livedb.Kind.Name, ""), many(9000, func(i int) (string, string) {
			return fmt.Sprintf("rows/w%d", i), fmt.Sprintf(`{"at":"a%05dV","title":"Dòng %d"}`, i, i)
		})},
	} {
		if c.recs != nil {
			e.fill(c.id, c.recs)
		}
		stop, done := make(chan struct{}), make(chan time.Duration)
		go func() {
			var worst time.Duration
			for {
				select {
				case <-stop:
					done <- worst
					return
				default:
				}
				start := time.Now()
				if _, err := e.a.pages.Access(context.Background(), e.owner.ID, c.id); err != nil {
					t.Error(err)
				}
				worst = max(worst, time.Since(start))
				time.Sleep(time.Millisecond)
			}
		}()
		start := time.Now()
		p := e.copyOf(e.owner, c.id, false)
		whole := time.Since(start)
		close(stop)
		worst := <-done
		t.Logf("%s: the copy took %v, others waited at most %v", c.name, whole.Round(time.Millisecond), worst.Round(time.Millisecond))
		if len(e.records(p.ID)) != len(c.recs) {
			t.Errorf("%s: %d records, want %d", c.name, len(e.records(p.ID)), len(c.recs))
		}
		if worst > 5*time.Second {
			t.Errorf("%s held others up for %v", c.name, worst)
		}
	}
}
