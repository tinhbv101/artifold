package pages

import (
	"fmt"
	"maps"
	"strings"
	"testing"
)

func (e *readEnv) broken(uid int) string {
	e.t.Helper()
	u := e.owner
	if uid == 1 {
		u = e.ed
	}
	b, err := e.svc.BrokenLinks(e.ctx, u)
	must(e.t, err)
	var out []string
	for _, l := range b.Links {
		out = append(out, l.PageTitle+":"+l.State+":"+l.TargetTitle)
	}
	return strings.Join(out, " ")
}

func TestBrokenLinksNeverTellWhetherAPageExists(t *testing.T) {
	e := newReadEnv(t)
	open, trashed, purged := e.create(t, e.owner, "Mở"), e.create(t, e.owner, "Bỏ"), e.create(t, e.owner, "Mất")
	secret := e.create(t, e.an, "Bí mật")
	theirs := e.create(t, e.an, "Rác của An")
	must(t, e.svc.Delete(e.ctx, e.owner, trashed.ID))
	must(t, e.svc.Delete(e.ctx, e.an, theirs.ID))
	e.exec(`DELETE FROM pages WHERE id = ?`, purged.ID)
	must(t, e.svc.SetRefs(e.ctx, e.page.ID, []string{open.ID, trashed.ID, purged.ID, secret.ID, theirs.ID, missingPage}))
	b, err := e.svc.BrokenLinks(e.ctx, e.owner)
	must(t, err)
	byTarget := map[string]BrokenLink{}
	for _, l := range b.Links {
		byTarget[l.TargetID] = l
	}
	if len(b.Links) != 5 || b.More {
		t.Fatalf("links = %+v", b)
	}
	if l := byTarget[trashed.ID]; l.State != LinkTrashed || l.TargetTitle != "Bỏ" {
		t.Errorf("my page in the trash = %+v", l)
	}
	for name, id := range map[string]string{"purged": purged.ID, "closed": secret.ID, "someone's trash": theirs.ID, "missing": missingPage} {
		want := BrokenLink{PageID: e.page.ID, PageTitle: "Nội quy", TargetID: id, State: LinkClosed}
		if got := byTarget[id]; got != want {
			t.Errorf("%s = %+v", name, got)
		}
	}
	if got, want := e.broken(1), strings.TrimSpace(strings.Repeat("Nội quy:closed: ", 6)); got != want {
		t.Errorf("another editor sees %q, want %q", got, want)
	}
	for name, u := range map[string]bool{"a reader": false, "a guest": true} {
		who := e.binh
		if u {
			who = e.ed
			who.External = true
		}
		if b, err := e.svc.BrokenLinks(e.ctx, who); err != nil || len(b.Links) != 0 {
			t.Errorf("%s sees %+v %v", name, b, err)
		}
	}
	must(t, e.svc.Delete(e.ctx, e.owner, e.page.ID))
	if got := e.broken(0); got != "" {
		t.Errorf("links from a page in the trash: %q", got)
	}
}

func TestBrokenLinksFindSharedBlocksWithoutTheirSource(t *testing.T) {
	e := newReadEnv(t)
	src, never, secret := e.create(t, e.owner, "Nguồn"), e.create(t, e.owner, "Chưa mở"), e.create(t, e.an, "Bí mật")
	plain := e.create(t, e.owner, "Trang thường")
	e.exec(`UPDATE pages SET live_kind = 'doc' WHERE id <> ?`, plain.ID)
	e.exec(`INSERT INTO live_stores(page_id, seq, bytes, records, kind) SELECT id, id IN (?, ?), 1, 1, 'doc' FROM pages`, src.ID, plain.ID)
	block := func(page, id, data string, deleted int) {
		e.t.Helper()
		e.exec(`INSERT INTO live_records(page_id, coll, id, data, seq, updated_by, updated_at, deleted) VALUES (?, 'blocks', ?, ?, 1, 1, 1, ?)`, page, id, data, deleted)
	}
	block(src.ID, "here", `{"type":"paragraph"}`, 0)
	block(src.ID, "gone", `{}`, 1)
	block(plain.ID, "old", `{"type":"paragraph"}`, 0)
	for i, to := range []string{plain.ID + "#old", src.ID + "#here", src.ID + "#gone", src.ID + "#gone", src.ID + "#", never.ID + "#x", secret.ID + "#x"} {
		page, id, _ := strings.Cut(to, "#")
		block(e.page.ID, fmt.Sprint("b", i), fmt.Sprintf(`{"type":"embed","page":%q,"block":%q}`, page, id), 0)
	}
	must(t, e.svc.SetRefs(e.ctx, e.page.ID, []string{src.ID, never.ID, secret.ID, plain.ID}))
	b, err := e.svc.BrokenLinks(e.ctx, e.owner)
	must(t, err)
	got := map[string]string{}
	for _, l := range b.Links {
		got[l.TargetID] = l.State + ":" + l.TargetTitle
	}
	if want := map[string]string{src.ID: "block:Nguồn", plain.ID: "block:Trang thường", secret.ID: "closed:"}; len(b.Links) != 3 || !maps.Equal(got, want) {
		t.Errorf("links = %+v", b.Links)
	}
}

func TestBrokenLinksAreCapped(t *testing.T) {
	e := newReadEnv(t)
	for i := range 2 {
		p := e.create(t, e.owner, fmt.Sprint("Trang ", i))
		var to []string
		for j := range 300 {
			to = append(to, fmt.Sprintf("00000000-0000-4000-8000-%012d", j))
		}
		must(t, e.svc.SetRefs(e.ctx, p.ID, to))
	}
	b, err := e.svc.BrokenLinks(e.ctx, e.owner)
	must(t, err)
	if len(b.Links) != maxBrokenLinks || !b.More {
		t.Errorf("%d links, more %v", len(b.Links), b.More)
	}
}
