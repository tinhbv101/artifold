package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	"teampages/internal/live/sheet"
	"teampages/internal/notify"
	"teampages/internal/pages"
)

type bulkAnswer struct {
	Code    int
	Message string
	Done    []string
	Failed  []struct{ ID, Title, Reason string }
	Pages   []string
	Others  string
	Confirm string
	Rest    []string
	Ask     *bulkAnswer
	body    string
}

func (c client) bulk(op string, ids []string, more ...string) bulkAnswer {
	c.t.Helper()
	v := url.Values{"op": {op}, "ids": ids, "csrf": {auth.CSRFToken(testCfg.SigningKey, c.sess)}}
	for i := 0; i+1 < len(more); i += 2 {
		v.Set(more[i], more[i+1])
	}
	w := c.do(http.MethodPost, "/bulk", strings.NewReader(v.Encode()), "application/x-www-form-urlencoded", false, "X-Requested-With", "fetch")
	out := bulkAnswer{Code: w.Code, body: w.Body.String()}
	if w.Code == http.StatusOK || w.Code == http.StatusConflict {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			c.t.Fatalf("%s: %v in %s", op, err, w.Body)
		}
	}
	return out
}

func (a bulkAnswer) reasons() map[string]string {
	out := map[string]string{}
	for _, f := range a.Failed {
		out[f.ID] = f.Reason
	}
	return out
}

func (e testEnv) tags(t *testing.T, c client, id string) []string {
	t.Helper()
	p, err := e.ps.Get(context.Background(), c.user, id)
	if err != nil {
		t.Fatal(err)
	}
	return p.Tags
}

func (e testEnv) inTrash(t *testing.T, c client) []string {
	t.Helper()
	list, err := e.ps.List(context.Background(), c.user, pages.ListFilter{Tab: pages.TabTrash})
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, p := range list {
		out = append(out, p.Title)
	}
	slices.Sort(out)
	return out
}

func check(t *testing.T, errs ...error) {
	t.Helper()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestBulkGoesOnAfterAPageThatFails(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	mine, his, secret, old := an.create("Của An"), binh.create("Của Bình"), binh.create("Bí mật"), an.create("Đã bỏ")
	check(t, e.ps.SetShare(ctx, binh.user, his.ID, an.user.Email, pages.RoleView), e.ps.Delete(ctx, an.user, old.ID))
	ids := []string{his.ID, secret.ID, "khong-co", old.ID, mine.ID, mine.ID}
	for _, op := range [][]string{{"tag", "tag", "quý 4"}, {"folder", "folder", ""}, {"share", "email", binh.user.Email, "role", "view"}, {"trash"}} {
		got := an.bulk(op[0], ids, op[1:]...)
		if got.Code != http.StatusOK || !slices.Equal(got.Done, []string{mine.ID}) || len(got.Failed) != 4 {
			t.Fatalf("%s = %+v", op[0], got)
		}
		why := got.reasons()
		if why[secret.ID] != why["khong-co"] || why[secret.ID] == "" || why[his.ID] == "" || why[old.ID] == "" {
			t.Errorf("%s: reasons = %v", op[0], why)
		}
		if strings.Contains(got.body, "Bí mật") {
			t.Errorf("%s names a page An cannot open: %s", op[0], got.body)
		}
		if got.Failed[0].Title != "Của Bình" || got.Failed[1].Title != "" || got.Failed[2].Title != "" || got.Failed[3].Title != "Đã bỏ" {
			t.Errorf("%s: failed = %+v", op[0], got.Failed)
		}
		if strings.Contains(got.body, "invalid input") {
			t.Errorf("%s shows an internal prefix: %s", op[0], got.body)
		}
	}
	if got := e.inTrash(t, an); !slices.Equal(got, []string{"Của An", "Đã bỏ"}) {
		t.Errorf("trash = %v", got)
	}
	if got := an.bulk("pin", []string{his.ID, secret.ID}); !slices.Equal(got.Done, []string{his.ID}) || len(got.Failed) != 1 {
		t.Errorf("pin = %+v", got)
	}
}

func TestBulkTagsAndFolders(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	a, b := an.create("Một"), an.create("Hai")
	_, err := e.ps.SetTags(context.Background(), an.user, a.ID, []string{"cũ"})
	check(t, err)
	an.bulk("tag", []string{a.ID, b.ID}, "tag", "#Mới")
	if got := e.tags(t, an, a.ID); !slices.Equal(got, []string{"cũ", "mới"}) {
		t.Errorf("tags = %v", got)
	}
	an.bulk("untag", []string{a.ID, b.ID}, "tag", "mới")
	if got := append(e.tags(t, an, a.ID), e.tags(t, an, b.ID)...); !slices.Equal(got, []string{"cũ"}) {
		t.Errorf("tags left = %v", got)
	}
	f, err := e.ps.CreateFolder(context.Background(), an.user, "Quý 4", 0)
	check(t, err)
	an.bulk("folder", []string{a.ID, b.ID}, "folder", fmt.Sprint(f.ID))
	for _, id := range []string{a.ID, b.ID} {
		if p, err := e.ps.Get(context.Background(), an.user, id); err != nil || p.FolderID != f.ID {
			t.Errorf("folder = %d, %v", p.FolderID, err)
		}
	}
}

func TestBulkRefusesABadRequestAsAWhole(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	p := an.create("Một")
	check(t, e.ps.InviteGuest(context.Background(), an.user, p.ID, "guest@out.test", "view", time.Now().Add(time.Hour)))
	guest := e.loginGuest(t, "guest@out.test")
	many := []string{p.ID}
	for i := range pages.MaxBulk {
		many = append(many, fmt.Sprint("x", i))
	}
	for name, got := range map[string]bulkAnswer{
		"too many":       an.bulk("trash", many),
		"none":           an.bulk("trash", nil),
		"unknown action": an.bulk("purge", []string{p.ID}),
		"no tag":         an.bulk("tag", []string{p.ID}, "tag", " # "),
		"comma":          an.bulk("tag", []string{p.ID}, "tag", "a,b"),
		"no such folder": an.bulk("folder", []string{p.ID}, "folder", "99"),
		"bad folder":     an.bulk("folder", []string{p.ID}, "folder", "x"),
		"stranger":       an.bulk("share", []string{p.ID}, "email", "la@example.com", "role", "view"),
		"no such group":  an.bulk("share", []string{p.ID}, "group", "99", "role", "view"),
		"owner role":     an.bulk("share", []string{p.ID}, "email", "an@example.com", "role", "owner"),
	} {
		if got.Code != http.StatusBadRequest || got.body == "" {
			t.Errorf("%s = %d %s", name, got.Code, got.body)
		}
	}
	if got := an.bulk("tag", append(slices.Repeat([]string{p.ID}, 150), many[:pages.MaxBulk]...), "tag", "x"); got.Code != http.StatusOK || len(got.Done) != 1 {
		t.Errorf("repeated ids = %d %s", got.Code, got.body)
	}
	if got := guest.bulk("pin", []string{p.ID}); got.Code != http.StatusNotFound {
		t.Errorf("a guest = %d", got.Code)
	}
	body := url.Values{"op": {"trash"}, "ids": {p.ID}}.Encode()
	if w := an.do(http.MethodPost, "/bulk", strings.NewReader(body), "application/x-www-form-urlencoded", false); w.Code != http.StatusForbidden {
		t.Errorf("without a token = %d", w.Code)
	}
	if got := e.inTrash(t, an); len(got) != 0 {
		t.Errorf("trash = %v", got)
	}
}

func (e testEnv) subpage(t *testing.T, owner client, parent, title string) pages.Page {
	t.Helper()
	p := owner.create(title)
	ctx := context.Background()
	check(t, e.ps.SetParent(ctx, owner.user, p.ID, parent, -1, ""), e.ps.SetInherit(ctx, owner.user, p.ID, true, ""))
	return p
}

func TestBulkSharingAsksOnceAboutSubpages(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	top, alone := an.create("Sổ tay"), an.create("Riêng")
	chosen := e.subpage(t, an, top.ID, "Quy trình")
	batches := 0
	e.ps.OnBatch(func(b pages.Batch) { batches++ })
	opens := func(id string) bool {
		_, err := e.ps.Get(ctx, binh.user, id)
		return err == nil
	}
	ids := []string{top.ID, chosen.ID, alone.ID}
	share := func(ids []string, confirm string) bulkAnswer {
		return an.bulk("share", ids, "email", binh.user.Email, "role", "view", "confirm", confirm)
	}
	pay := e.subpage(t, an, top.ID, "Bảng lương")
	ask := share(ids, "")
	if ask.Code != http.StatusConflict || !slices.Equal(ask.Pages, []string{"Bảng lương"}) || ask.Confirm == "" || ask.Message == "" {
		t.Fatalf("question = %+v", ask)
	}
	if opens(top.ID) || opens(alone.ID) || batches != 0 {
		t.Fatal("something was shared before the answer")
	}
	e.subpage(t, an, top.ID, "Thưởng Tết")
	again := share(ids, ask.Confirm)
	if again.Code != http.StatusConflict || !slices.Equal(again.Pages, []string{"Bảng lương", "Thưởng Tết"}) || opens(top.ID) {
		t.Fatalf("after another subpage = %+v", again)
	}
	if other := share(ids[:2], again.Confirm); other.Code != http.StatusConflict || opens(top.ID) {
		t.Fatalf("another set with the same answer = %+v", other)
	}
	if edit := an.bulk("share", ids, "email", binh.user.Email, "role", "edit", "confirm", again.Confirm); edit.Code != http.StatusConflict {
		t.Fatalf("another role with the same answer = %+v", edit)
	}
	done := share(ids, again.Confirm)
	if done.Code != http.StatusOK || len(done.Done) != 3 || len(done.Failed) != 0 || batches != 1 {
		t.Fatalf("confirmed = %+v, %d batches", done, batches)
	}
	if !opens(pay.ID) || !opens(alone.ID) {
		t.Error("a page is not shared")
	}
	if got := share(ids, ""); got.Code != http.StatusOK || len(got.Done) != 0 || len(got.Failed) != 3 || batches != 1 {
		t.Errorf("sharing again = %+v, %d batches", got, batches)
	}
}

func TestBulkSharingHidesSubpagesOfOthers(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh, chi := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com")
	top := an.create("Sổ tay")
	check(t, e.ps.SetShare(ctx, an.user, top.ID, chi.user.Email, pages.RoleEdit))
	hers := chi.create("Lương của Chi")
	check(t, e.ps.SetParent(ctx, chi.user, hers.ID, top.ID, -1, ""), e.ps.SetTeamAccess(ctx, chi.user, hers.ID, pages.RoleNone))
	err := e.ps.SetInherit(ctx, chi.user, hers.ID, true, "")
	if g, ok := err.(*pages.AudienceError); ok {
		err = e.ps.SetInherit(ctx, chi.user, hers.ID, true, g.Hash)
	}
	check(t, err)
	_, openErr := e.ps.Get(ctx, an.user, hers.ID)
	ask := an.bulk("share", []string{top.ID}, "email", binh.user.Email, "role", "view")
	if ask.Code != http.StatusConflict {
		t.Fatalf("question = %+v", ask)
	}
	if named := slices.Contains(ask.Pages, "Lương của Chi"); named != (openErr == nil) {
		t.Errorf("named %v, An opens it: %v", named, openErr == nil)
	}
}

func TestBulkTrashIsUndoneExactly(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	before, top, alone := an.create("Bỏ từ trước"), an.create("Sổ tay"), an.create("Riêng")
	sub, stays := e.subpage(t, an, top.ID, "Quy trình"), e.subpage(t, an, top.ID, "Ở lại")
	check(t, e.ps.SetShare(ctx, an.user, top.ID, binh.user.Email, pages.RoleView), e.ps.Delete(ctx, an.user, before.ID))
	got := an.bulk("trash", []string{before.ID, top.ID, sub.ID, alone.ID})
	if got.Code != http.StatusOK || !slices.Equal(got.Done, []string{top.ID, sub.ID, alone.ID}) || len(got.Failed) != 1 {
		t.Fatalf("trash = %+v", got)
	}
	if in := e.inTrash(t, an); !slices.Equal(in, []string{"Bỏ từ trước", "Quy trình", "Riêng", "Sổ tay"}) {
		t.Fatalf("in the trash: %v", in)
	}
	if p, err := e.ps.Get(ctx, an.user, stays.ID); err != nil || p.DeletedAt != nil {
		t.Errorf("a subpage that was not chosen = %v, %v", p.DeletedAt, err)
	}
	ask := an.bulk("restore", got.Done)
	if ask.Code != http.StatusConflict || !slices.Equal(ask.Pages, []string{"Quy trình", "Ở lại"}) || len(e.inTrash(t, an)) != 4 {
		t.Fatalf("undo asks %+v", ask)
	}
	back := an.bulk("restore", got.Done, "confirm", ask.Confirm)
	if back.Code != http.StatusOK || len(back.Done) != 3 || len(back.Failed) != 0 {
		t.Fatalf("undo = %+v", back)
	}
	if in := e.inTrash(t, an); !slices.Equal(in, []string{"Bỏ từ trước"}) {
		t.Errorf("still in the trash: %v", in)
	}
	if again := an.bulk("restore", got.Done); len(again.Done) != 0 || len(again.Failed) != 3 {
		t.Errorf("undo twice = %+v", again)
	}
}

func TestBulkRestoreAsksAboutPublicData(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an := e.login(t, "an@example.com")
	fund, plain := an.createSheet("Sổ quỹ"), an.create("Trang thường")
	dash := an.createKind("Tuần này", dashboard.Kind, "")
	_, err := e.live.Update(ctx, an.user.ID, dash.ID, dashboard.Kind.Name, 10, func(int64, []live.Record) ([]live.Op, error) {
		card, err := json.Marshal(dashboard.Card{Type: "kpi", W: 3, H: 2, Source: &dashboard.Source{Page: fund.ID, Kind: sheet.Kind.Name, Range: "A1", Agg: "sum"}})
		return []live.Op{{Op: "set", Coll: "cards", ID: "c1", Data: card}, {Op: "set", Coll: "settings", ID: "main", Data: json.RawMessage(`{"public":1}`)}}, err
	})
	check(t, err)
	slug, title, on := "so-tay", "Sổ tay", true
	_, err = e.ps.WriteSite(ctx, an.user, 0, pages.SitePatch{Slug: &slug, Title: &title, Published: &on, Nav: &[]pages.SiteNav{{PageID: dash.ID}}})
	check(t, err)
	ids := an.bulk("trash", []string{dash.ID, plain.ID}).Done
	ask := an.bulk("restore", ids)
	if ask.Code != http.StatusConflict || !strings.Contains(ask.Message, "Sổ quỹ") || !strings.Contains(ask.Message, "“Tuần này”") || strings.Contains(ask.Message, "Bảng điều khiển này") || strings.Contains(ask.Message, "Trang thường") || len(e.inTrash(t, an)) != 2 {
		t.Fatalf("question = %+v", ask)
	}
	if back := an.bulk("restore", ids, "confirm", ask.Confirm); back.Code != http.StatusOK || len(back.Done) != 2 {
		t.Errorf("confirmed = %+v", back)
	}

	ids = an.bulk("trash", []string{dash.ID, fund.ID}).Done
	both := an.bulk("restore", ids)
	if both.Code != http.StatusConflict || !strings.Contains(both.Message, "“Sổ quỹ”") || !strings.Contains(both.Message, "“Tuần này”") || len(e.inTrash(t, an)) != 2 {
		t.Fatalf("with its source also in the trash = %+v", both)
	}
	if back := an.bulk("restore", ids, "confirm", both.Confirm); back.Code != http.StatusOK || len(back.Done) != 2 || len(back.Rest) != 0 {
		t.Errorf("one answer for both = %+v", back)
	}

	ids = an.bulk("trash", []string{fund.ID, plain.ID}).Done
	source := an.bulk("restore", ids)
	if source.Code != http.StatusConflict || !strings.Contains(source.Message, "“Sổ quỹ”") || !strings.Contains(source.Message, "“Tuần này”") || len(e.inTrash(t, an)) != 2 {
		t.Fatalf("the source of a public dashboard = %+v", source)
	}
	if back := an.bulk("restore", ids, "confirm", source.Confirm); back.Code != http.StatusOK || len(back.Done) != 2 {
		t.Errorf("the source = %+v", back)
	}
}

func TestBulkWorksOnLockedPages(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	p := an.create("Đã chốt")
	err := e.ps.Lock(context.Background(), an.user, p.ID)
	check(t, err)
	for _, op := range [][]string{{"tag", "tag", "x"}, {"untag", "tag", "x"}, {"folder", "folder", ""}, {"pin"}, {"share", "email", binh.user.Email, "role", "view"}, {"trash"}, {"restore"}} {
		if got := an.bulk(op[0], []string{p.ID}, op[1:]...); got.Code != http.StatusOK || len(got.Done) != 1 {
			t.Errorf("%s = %+v", op[0], got)
		}
	}
}

func TestListOffersSelection(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	p, invited := an.create("Kế hoạch"), an.create("Mời khách")
	check(t, e.ps.InviteGuest(context.Background(), an.user, invited.ID, "guest@out.test", "view", time.Now().Add(time.Hour)))
	guest := e.loginGuest(t, "guest@out.test")
	body := an.get("/").Body.String()
	for _, want := range []string{`id="pick-` + p.ID + `"`, `data-bulk-toggle`, `id="bulk"`, `/static/bulk.js`, `data-bulk-op="pin"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	if strings.Contains(body, `data-bulk-op="restore"`) {
		t.Error("restore is offered outside the trash")
	}
	check(t, e.ps.Delete(context.Background(), an.user, p.ID))
	trash := an.get("/?tab=trash").Body.String()
	if !strings.Contains(trash, `data-bulk-op="restore"`) || strings.Contains(trash, `data-bulk-op="pin"`) || !strings.Contains(trash, `id="pick-`+p.ID) {
		t.Error("the trash does not offer restore alone")
	}
	if body := guest.get("/").Body.String(); !strings.Contains(body, "Mời khách") || strings.Contains(body, "data-bulk") || strings.Contains(body, "pick-") {
		t.Error("a guest is offered the selection")
	}
}

func TestBulkKeepsOneAuditEntryPerPageAndOneNote(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	e.ps.OnBatch(func(b pages.Batch) { notify.New(e.notes, e.ps, e.store).Batch(ctx, b) })
	a, b := an.create("Một"), an.create("Hai")
	an.bulk("share", []string{a.ID, b.ID}, "email", binh.user.Email, "role", "view")
	an.bulk("trash", []string{a.ID, b.ID})
	for _, action := range []string{"share", "delete"} {
		var n int
		check(t, e.db.QueryRow(`SELECT COUNT(DISTINCT page_id) FROM audit_log WHERE action = ?`, action).Scan(&n))
		if n != 2 {
			t.Errorf("%s: %d entries, want one a page", action, n)
		}
	}
	an.bulk("restore", []string{a.ID, b.ID})
	body := binh.get("/activity").Body.String()
	if strings.Count(body, "đã chia sẻ 2 trang với bạn") != 1 || !strings.Contains(body, `href="/?tab=shared"`) {
		t.Errorf("activity = %s", body)
	}
}

func (e testEnv) longestWait(do func()) time.Duration {
	stop, done := make(chan struct{}), make(chan time.Duration)
	go func() {
		longest := time.Duration(0)
		for {
			select {
			case <-stop:
				done <- longest
				return
			default:
				at := time.Now()
				var one int
				_ = e.db.QueryRow(`SELECT 1`).Scan(&one)
				longest = max(longest, time.Since(at))
				time.Sleep(time.Millisecond)
			}
		}
	}()
	do()
	close(stop)
	return <-done
}

func TestBulkSharingOfNestedPagesDoesNotHoldTheServer(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, an := e.login(t, "admin@example.com"), e.login(t, "an@example.com")
	g, err := e.ps.CreateGroup(ctx, admin.user, "Cả công ty")
	check(t, err)
	tx, err := e.db.Begin()
	check(t, err)
	defer tx.Rollback()
	for i := range 200 {
		id := 1000 + i
		_, err := tx.Exec(`INSERT INTO users(id, email, created_at) VALUES (?, ?, 0)`, id, fmt.Sprintf("u%d@example.com", id))
		check(t, err)
		_, err = tx.Exec(`INSERT INTO user_group_members(group_id, user_id) VALUES (?, ?)`, g.ID, id)
		check(t, err)
	}
	page := func(id string, parent any) {
		_, err := tx.Exec(`INSERT INTO pages(id, owner_id, title, current_version, created_at, updated_at, live_kind, parent_id, inherit_access)
			VALUES (?1, ?2, ?1, 1, 0, 0, '', ?3, ?3 IS NOT NULL)`, id, an.user.ID, parent)
		check(t, err)
	}
	var ids []string
	for i := range pages.MaxBulk {
		id, parent := fmt.Sprintf("chosen-%03d", i), any(nil)
		if i%10 > 0 {
			parent = ids[i-1]
		}
		page(id, parent)
		ids = append(ids, id)
		for j := range 10 {
			page(fmt.Sprintf("%s-sub-%d", id, j), id)
		}
	}
	check(t, tx.Commit())

	send := func(confirm string) (got bulkAnswer, took, wait time.Duration) {
		at := time.Now()
		wait = e.longestWait(func() {
			got = an.bulk("share", ids, "group", fmt.Sprint(g.ID), "role", "view", "confirm", confirm)
			took = time.Since(at)
		})
		return got, took, wait
	}
	ask, took, wait := send("")
	t.Logf("question %v, longest wait of another request %v", took, wait)
	if ask.Code != http.StatusConflict || len(ask.Pages) != 1000 {
		t.Fatalf("question = %d, %d pages", ask.Code, len(ask.Pages))
	}
	if took > time.Second {
		t.Errorf("the question took %v", took)
	}
	done, took, wait := send(ask.Confirm)
	t.Logf("sharing %v, longest wait of another request %v", took, wait)
	if len(done.Done) != len(ids) || wait > time.Second {
		t.Errorf("shared %d, another request waited %v", len(done.Done), wait)
	}

	an.bulk("trash", ids)
	at := time.Now()
	var back bulkAnswer
	wait = e.longestWait(func() { back = an.bulk("restore", ids) })
	t.Logf("restore question %v, longest wait of another request %v, answer %d", time.Since(at), wait, back.Code)
	if back.Code != http.StatusConflict && !strings.Contains(back.body, "hãy chọn ít trang hơn") || wait > 1500*time.Millisecond {
		t.Errorf("restore question = %d %.200s, another request waited %v", back.Code, back.body, wait)
	}
}

func TestBulkSharingAsksForAMemberWhoNeverSignedIn(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an := e.login(t, "an@example.com")
	check(t, e.store.AddAllowed(ctx, "moi@example.com"))
	top := an.create("Sổ tay")
	e.subpage(t, an, top.ID, "Bảng lương")
	ask := an.bulk("share", []string{top.ID}, "email", "moi@example.com", "role", "view")
	if ask.Code != http.StatusConflict || !slices.Equal(ask.Pages, []string{"Bảng lương"}) {
		t.Fatalf("question = %+v", ask)
	}
	if got := an.bulk("share", []string{top.ID}, "email", "moi@example.com", "role", "view", "confirm", ask.Confirm); got.Code != http.StatusOK || len(got.Done) != 1 {
		t.Errorf("confirmed = %+v", got)
	}
}

func TestNewsNamesABatch(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	e.ps.OnBatch(func(b pages.Batch) { notify.New(e.notes, e.ps, e.store).Batch(ctx, b) })
	an.bulk("share", []string{an.create("Một").ID, an.create("Hai").ID}, "email", binh.user.Email, "role", "view")
	if body := binh.get("/activity/new?after=0").Body.String(); !strings.Contains(body, "đã chia sẻ 2 trang với bạn") || strings.Contains(body, "bình luận") {
		t.Errorf("news = %s", body)
	}
}
