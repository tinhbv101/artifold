package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

type access struct {
	*pages.Service
	users *auth.Store
}

func (a access) UserName(ctx context.Context, id int64) (string, error) {
	u, err := a.users.UserByID(ctx, id)
	return u.Name, err
}

type env struct {
	srv                   *live.Server
	ps                    *pages.Service
	svc                   *Service
	owner, editor, viewer auth.User
	dash                  string
	mu                    sync.Mutex
	published             []string
}

func newEnv(t *testing.T) *env {
	t.Helper()
	d, err := db.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx := context.Background()
	users := auth.NewStore(d, "admin@example.com", time.Hour, time.Now)
	kinds := []live.Kind{Kind, sheet.Kind, livedb.Kind}
	e := &env{}
	e.ps = pages.NewService(d, users, t.TempDir(), pages.Limits{MaxFileBytes: 1 << 20, MaxVersionBytes: 1 << 20, MaxFiles: 10}, live.Markers(kinds), time.Now)
	e.srv = live.NewServer(live.NewStore(d, time.Now), live.NewHub(), access{e.ps, users}, []byte("k"), kinds, time.Now)
	e.svc = NewService(e.srv, func(id string) {
		e.mu.Lock()
		defer e.mu.Unlock()
		e.published = append(e.published, id)
	}, nil)
	user := func(email string) auth.User {
		if err := users.AddAllowed(ctx, email); err != nil {
			t.Fatal(err)
		}
		u, err := users.UpsertUser(ctx, email, email[:1], "")
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	e.owner, e.editor, e.viewer = user("o@example.com"), user("e@example.com"), user("v@example.com")
	e.dash = e.page(t, e.owner, `<script src="_rt/dashboard@1.js"></script>`, nil)
	e.share(t, e.dash, e.editor, pages.RoleEdit)
	e.share(t, e.dash, e.viewer, pages.RoleView)
	return e
}

func (e *env) page(t *testing.T, u auth.User, shell string, seed []byte) string {
	t.Helper()
	files := []pages.File{{Path: "index.html", Data: []byte(shell)}}
	if seed != nil {
		files = append(files, pages.File{Path: sheet.Kind.SeedFile, Data: seed})
	}
	p, err := e.ps.Create(context.Background(), u, "p", files)
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func (e *env) share(t *testing.T, page string, u auth.User, role pages.Role) {
	t.Helper()
	owner, _, err := e.ps.OwnerVersion(context.Background(), page)
	if err != nil {
		t.Fatal(err)
	}
	ou, err := e.ownerUser(owner)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(context.Background(), ou, page, u.Email, role); err != nil {
		t.Fatal(err)
	}
}

func (e *env) unshare(t *testing.T, page string, u auth.User) {
	t.Helper()
	if err := e.ps.RemoveShare(context.Background(), e.owner, page, u.Email); err != nil {
		t.Fatal(err)
	}
}

func (e *env) write(t *testing.T, u auth.User, ops ...live.Op) error {
	t.Helper()
	time.Sleep(60 * time.Millisecond)
	_, err := e.srv.Update(context.Background(), u.ID, e.dash, Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
	return err
}

func (e *env) binder(t *testing.T, id string) int64 {
	t.Helper()
	v, err := e.srv.View(context.Background(), e.owner.ID, e.dash, Kind.Name)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range Load(v.Records).Cards {
		if c.ID == id {
			return c.By
		}
	}
	t.Fatalf("no card %s", id)
	return 0
}

func TestBindingNeedsTheBindersOwnAccess(t *testing.T) {
	e := newEnv(t)
	secret, theirs := e.sheet(t, e.owner, 2), e.sheet(t, e.editor, 3)
	raw := func(page, title string) json.RawMessage {
		return json.RawMessage(`{"type":"kpi","x":0,"y":0,"w":3,"h":2,"title":"` + title + `","source":{"agg":"sum","range":"A1","kind":"sheet","page":"` + page + `"}}`)
	}
	set := func(id, page string) live.Op { return live.Op{Op: "set", Coll: "cards", ID: id, Data: raw(page, "")} }
	source := func(page string) map[string]json.RawMessage {
		return map[string]json.RawMessage{"source": json.RawMessage(`{"page":"` + page + `","kind":"sheet","range":"A1","agg":"sum"}`)}
	}
	var refused *live.RefusedError
	if err := e.write(t, e.owner, set("c0", theirs)); !errors.As(err, &refused) {
		t.Errorf("the dashboard owner bound a sheet they cannot view: %v", err)
	}
	if err := e.write(t, e.owner, set("c1", secret)); err != nil {
		t.Fatal(err)
	}
	for name, ops := range map[string][]live.Op{
		"new card":                 {set("c2", secret)},
		"delete and set again":     {{Op: "delete", Coll: "cards", ID: "c1"}, set("c1", secret)},
		"patch source of own card": {{Op: "set", Coll: "cards", ID: "c3", Data: json.RawMessage(`{"type":"kpi","x":0,"y":0,"w":3,"h":2}`)}, {Op: "patch", Coll: "cards", ID: "c3", Fields: source(secret)}},
		"other range": {{Op: "patch", Coll: "cards", ID: "c1", Fields: map[string]json.RawMessage{
			"source": json.RawMessage(`{"page":"` + secret + `","kind":"sheet","range":"A1:B9","agg":"sum"}`)}}},
	} {
		if err := e.write(t, e.editor, ops...); !errors.As(err, &refused) {
			t.Errorf("%s: editor without access bound the source: %v", name, err)
		}
	}
	if err := e.write(t, e.editor, live.Op{Op: "set", Coll: "cards", ID: "c1", Data: raw(secret, "Đổi tên")}); err != nil {
		t.Errorf("an editor cannot rename a card whose source stays: %v", err)
	}
	if by := e.binder(t, "c1"); by != e.owner.ID {
		t.Errorf("binder after another editor's rename = %d", by)
	}
}

func TestUnchangedSourceNeverChangesTheBinder(t *testing.T) {
	e := newEnv(t)
	secret := e.sheet(t, e.owner, 2)
	e.share(t, secret, e.editor, pages.RoleView)
	if err := errors.Join(e.card(t, e.editor, "c1", secret), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	e.unshare(t, secret, e.editor)
	reordered := `{"type":"kpi","x":4,"y":0,"w":3,"h":2,"source":{"agg":"sum","range":"A1","kind":"sheet","page":"` + secret + `"}}`
	if err := e.write(t, e.owner, live.Op{Op: "set", Coll: "cards", ID: "c1", Data: json.RawMessage(reordered)}); err != nil {
		t.Fatal(err)
	}
	if got := shown(e.compute(t, e.owner.ID, true)); e.binder(t, "c1") != e.editor.ID || got["c1"] != "denied" {
		t.Errorf("after the owner moved the card: binder %d, public sees %v", e.binder(t, "c1"), got)
	}
	if r := e.compute(t, e.owner.ID, false).Cards["c1"]; !r.Rebind {
		t.Errorf("the owner is not told to choose the source again: %+v", r)
	}
	if r := e.compute(t, e.owner.ID, true).Cards["c1"]; r.Rebind || r.Binder != "" {
		t.Errorf("a public viewer learns who chose the source: %+v", r)
	}
	if err := e.write(t, e.editor, live.Op{Op: "delete", Coll: "cards", ID: "c1"}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	snaps, err := e.srv.History(ctx, e.owner.ID, e.dash)
	if err != nil || len(snaps) == 0 {
		t.Fatalf("snapshots %d %v", len(snaps), err)
	}
	if _, err := e.srv.Restore(ctx, e.owner.ID, e.dash, snaps[0].ID); err != nil {
		t.Fatal(err)
	}
	if by := e.binder(t, "c1"); by != e.editor.ID {
		t.Errorf("binder after the owner's restore = %d", by)
	}
	if err := e.write(t, e.owner, live.Op{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":1}`)}); err != nil {
		t.Fatal(err)
	}
	if got := shown(e.compute(t, e.owner.ID, true)); got["c1"] != "denied" {
		t.Errorf("after the owner's restore the public sees %v", got)
	}
}

func (e *env) ownerUser(id int64) (auth.User, error) {
	for _, u := range []auth.User{e.owner, e.editor, e.viewer} {
		if u.ID == id {
			return u, nil
		}
	}
	return auth.User{}, errors.New("no user")
}

func (e *env) sheet(t *testing.T, u auth.User, n int) string {
	t.Helper()
	seed, _ := json.Marshal([]any{map[string]any{"set": "A1", "input": n}})
	return e.page(t, u, `<script src="_rt/sheet@1.js"></script>`, seed)
}

func (e *env) card(t *testing.T, u auth.User, id, page string) error {
	t.Helper()
	data, _ := json.Marshal(Card{Type: "kpi", W: 3, H: 2, Title: id, Source: &Source{Page: page, Kind: "sheet", Range: "A1", Agg: "sum"}})
	_, err := e.srv.Update(context.Background(), u.ID, e.dash, Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "cards", ID: id, Data: data}}, nil
	})
	return err
}

func (e *env) setPublic(u auth.User, on int) error {
	_, err := e.srv.Update(context.Background(), u.ID, e.dash, Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
		return []live.Op{{Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":` + string(rune('0'+on)) + `}`)}}, nil
	})
	return err
}

func (e *env) compute(t *testing.T, uid int64, public bool) Out {
	t.Helper()
	out, err := e.svc.Compute(context.Background(), e.dash, Kind.Name, uid, public)
	if err != nil {
		t.Fatal(err)
	}
	return out.(Out)
}

func shown(o Out) map[string]string {
	m := map[string]string{}
	for id, r := range o.Cards {
		switch {
		case r.Denied:
			m[id] = "denied"
		case r.Value != nil:
			m[id] = string(rune('0' + int(*r.Value)))
		default:
			m[id] = "error:" + r.Error
		}
	}
	return m
}

func TestComputeUsesEachReadersAccess(t *testing.T) {
	e := newEnv(t)
	shared, secret := e.sheet(t, e.owner, 1), e.sheet(t, e.owner, 2)
	e.share(t, shared, e.editor, pages.RoleView)
	e.share(t, shared, e.viewer, pages.RoleView)
	e.share(t, secret, e.editor, pages.RoleView)
	mine := e.sheet(t, e.editor, 3)
	for _, err := range []error{e.card(t, e.owner, "c1", shared), e.card(t, e.editor, "c2", secret), e.card(t, e.owner, "c3", secret), e.card(t, e.editor, "c4", mine)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	e.unshare(t, secret, e.editor)
	want := map[string]map[string]string{
		"owner":  {"c1": "1", "c2": "denied", "c3": "2", "c4": "denied"},
		"editor": {"c1": "1", "c2": "denied", "c3": "denied", "c4": "3"},
		"viewer": {"c1": "1", "c2": "denied", "c3": "denied", "c4": "denied"},
	}
	for name, u := range map[string]auth.User{"owner": e.owner, "editor": e.editor, "viewer": e.viewer} {
		got := shown(e.compute(t, u.ID, false))
		if len(got) != 4 || got["c1"] != want[name]["c1"] || got["c2"] != want[name]["c2"] || got["c3"] != want[name]["c3"] || got["c4"] != want[name]["c4"] {
			t.Errorf("%s sees %v, want %v", name, got, want[name])
		}
	}
	if err := e.ps.Delete(context.Background(), e.owner, shared); err != nil {
		t.Fatal(err)
	}
	if got := shown(e.compute(t, e.viewer.ID, false)); got["c1"] != "denied" {
		t.Errorf("trashed source = %v", got)
	}
}

func TestPublicDataNeedsTheOwnersSwitch(t *testing.T) {
	e := newEnv(t)
	secret := e.sheet(t, e.owner, 2)
	e.share(t, secret, e.editor, pages.RoleView)
	other := e.sheet(t, e.owner, 5)
	e.share(t, other, e.editor, pages.RoleView)
	if err := errors.Join(e.card(t, e.owner, "c1", secret), e.card(t, e.editor, "c2", other)); err != nil {
		t.Fatal(err)
	}
	e.unshare(t, other, e.editor)
	off := e.compute(t, e.owner.ID, true)
	if !off.Hidden || len(off.Cards) != 0 || off.Public {
		t.Fatalf("public with the switch off = %+v", off)
	}
	var refused *live.RefusedError
	if err := e.setPublic(e.editor, 1); !errors.As(err, &refused) {
		t.Fatalf("editor turned public data on: %v", err)
	}
	if err := e.setPublic(e.owner, 1); err != nil {
		t.Fatal(err)
	}
	on := e.compute(t, e.owner.ID, true)
	if got := shown(on); on.Hidden || !on.Public || got["c1"] != "2" || got["c2"] != "denied" {
		t.Fatalf("public with the switch on = %+v %v", on, got)
	}
	for _, r := range on.Cards {
		if r.Meta != nil {
			t.Errorf("public result carries source meta %+v", r.Meta)
		}
	}
	member := e.compute(t, e.editor.ID, false)
	if got := shown(member); !member.Public || got["c2"] != "denied" || got["c1"] != "2" {
		t.Fatalf("member = %+v %v", member, got)
	}
}

func TestChangedFansOutThrottled(t *testing.T) {
	e := newEnv(t)
	e.svc.every = 60 * time.Millisecond
	src, unrelated := e.sheet(t, e.owner, 1), e.sheet(t, e.owner, 1)
	if err := e.card(t, e.owner, "c1", src); err != nil {
		t.Fatal(err)
	}
	e.svc.Changed(src)
	if n := e.count(); n != 0 {
		t.Fatalf("published %d before anyone read the dashboard", n)
	}
	e.compute(t, e.viewer.ID, false)
	for range 10 {
		e.svc.Changed(src)
		e.svc.Changed(unrelated)
	}
	if n := e.count(); n != 1 {
		t.Fatalf("published %d at once, want 1", n)
	}
	time.Sleep(200 * time.Millisecond)
	if n := e.count(); n != 2 {
		t.Fatalf("published %d after the window, want 2", n)
	}
	e.svc.Changed(src)
	if n := e.count(); n != 3 {
		t.Fatalf("published %d after a quiet window, want 3", n)
	}
	time.Sleep(200 * time.Millisecond)
	if n := e.count(); n != 3 {
		t.Fatalf("published %d with no trailing change, want 3", n)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, id := range e.published {
		if id != e.dash {
			t.Fatalf("published %s", id)
		}
	}
}

func (e *env) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.published)
}

func TestSharedSourceDataNeverOutlivesAccessOrAnEdit(t *testing.T) {
	e := newEnv(t)
	src := e.sheet(t, e.owner, 1)
	e.share(t, src, e.editor, pages.RoleEdit)
	e.share(t, src, e.viewer, pages.RoleView)
	if err := e.card(t, e.editor, "c1", src); err != nil {
		t.Fatal(err)
	}
	see := func(u auth.User) string { return shown(e.compute(t, u.ID, false))["c1"] }
	if a, b := see(e.owner), see(e.viewer); a != "1" || b != "1" {
		t.Fatalf("owner sees %s, viewer %s", a, b)
	}
	if n := len(e.svc.shared); n != 1 {
		t.Fatalf("%d copies of the source are held, want 1", n)
	}
	e.setFirstCell(t, src, 7)
	if got := see(e.viewer); got != "7" {
		t.Errorf("right after an edit the viewer sees %s", got)
	}
	e.unshare(t, src, e.viewer)
	if got := see(e.viewer); got != "denied" {
		t.Errorf("right after losing access the viewer sees %s", got)
	}
	if got := see(e.owner); got != "7" {
		t.Errorf("the owner sees %s", got)
	}
	e.unshare(t, src, e.editor)
	if got := see(e.owner); got != "denied" {
		t.Errorf("after the binder lost access the owner sees %s", got)
	}
}

func (e *env) setFirstCell(t *testing.T, page string, n int) {
	t.Helper()
	_, err := e.srv.Update(context.Background(), e.owner.ID, page, sheet.Kind.Name, 10, func(_ int64, recs []live.Record) ([]live.Op, error) {
		g := sheet.Load(recs)
		row, col, err := g.Parse(g.Tabs()[0].ID, "A1")
		cell := json.RawMessage(fmt.Sprintf(`{"in":%d}`, n))
		return []live.Op{{Op: "patch", Coll: "rows", ID: row, Fields: map[string]json.RawMessage{col: cell}}}, err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestReadersShareOneSourceAtOnce(t *testing.T) {
	e := newEnv(t)
	src := e.sheet(t, e.owner, 1)
	e.share(t, src, e.viewer, pages.RoleView)
	if err := errors.Join(e.card(t, e.owner, "c1", src), e.card(t, e.owner, "c2", src)); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Go(func() {
			uid := []int64{e.owner.ID, e.viewer.ID}[i%2]
			out, err := e.svc.Compute(context.Background(), e.dash, Kind.Name, uid, false)
			if err != nil {
				t.Error(err)
				return
			}
			if got := shown(out.(Out)); got["c1"] != "1" || got["c2"] != "1" {
				t.Errorf("reader %d sees %v", i, got)
			}
		})
	}
	wg.Wait()
}

func TestSourceTitleOnlyForMembersWhoMayViewIt(t *testing.T) {
	e := newEnv(t)
	src := e.sheet(t, e.owner, 1)
	if err := e.ps.Rename(context.Background(), e.owner, src, "Sổ quỹ"); err != nil {
		t.Fatal(err)
	}
	e.share(t, src, e.editor, pages.RoleView)
	if err := errors.Join(e.card(t, e.editor, "c1", src), e.setPublic(e.owner, 1)); err != nil {
		t.Fatal(err)
	}
	title := func(u auth.User, public bool) string { return e.compute(t, u.ID, public).Cards["c1"].Title }
	if o, v, p := title(e.owner, false), title(e.viewer, false), title(e.owner, true); o != "Sổ quỹ" || v != "" || p != "" {
		t.Errorf("titles: owner %q, member without access %q, public %q", o, v, p)
	}
	e.unshare(t, src, e.editor)
	if o, former, p := title(e.owner, false), title(e.editor, false), title(e.owner, true); o != "Sổ quỹ" || former != "" || p != "" {
		t.Errorf("titles after the binder lost access: owner %q, binder %q, public %q", o, former, p)
	}
}

func TestExposedNamesTheSourcesVisitorsWouldSee(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	fund, lost, theirs := e.sheet(t, e.owner, 1), e.sheet(t, e.owner, 2), e.sheet(t, e.editor, 3)
	if err := e.ps.Rename(ctx, e.owner, fund, "Sổ quỹ"); err != nil {
		t.Fatal(err)
	}
	e.share(t, lost, e.editor, pages.RoleView)
	if err := errors.Join(e.card(t, e.owner, "c1", fund), e.card(t, e.owner, "c2", fund), e.card(t, e.editor, "c3", lost), e.card(t, e.editor, "c4", theirs)); err != nil {
		t.Fatal(err)
	}
	e.unshare(t, lost, e.editor)
	if got, err := Exposed(ctx, e.srv, e.owner.ID, e.dash); err != nil || len(got) != 0 {
		t.Fatalf("with public data off = %v %v", got, err)
	}
	if err := e.setPublic(e.owner, 1); err != nil {
		t.Fatal(err)
	}
	got, err := Exposed(ctx, e.srv, e.owner.ID, e.dash)
	if err != nil || len(got) != 1 || got[0] != (MetaItem{ID: fund, Name: "Sổ quỹ"}) {
		t.Fatalf("exposed = %v %v", got, err)
	}
}
