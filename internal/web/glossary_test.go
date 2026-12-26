package web

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/glossary"
	"teampages/internal/live/doc"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type glossaryAnswer struct {
	On    bool
	Terms []struct {
		ID            int64
		Term, Meaning string
		Place         string
		Also          []string
		Page          *struct{ ID, Title string }
	}
}

func (c client) glossary(t *testing.T, id string) glossaryAnswer {
	t.Helper()
	w := c.get("/a/" + id + "/glossary")
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("glossary of the page = %d %q %s", w.Code, w.Header().Get("Cache-Control"), w.Body)
	}
	var out glossaryAnswer
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func (e testEnv) docPage(t *testing.T, c client, script string) pages.Page {
	t.Helper()
	files := templates.Shell(doc.Kind.Name, "Tài liệu", nil)
	files[0].Data = []byte(strings.Replace(string(files[0].Data), "</body>", script+"</body>", 1))
	p, err := e.ps.Create(context.Background(), c.user, "Tài liệu", files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE pages SET live_kind = 'doc' WHERE id = ?`, p.ID); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestGlossaryPageAddsChangesAndDeletes(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	in := url.Values{"term": {"KPI"}, "spellings": {"chỉ số chính\n\nchỉ tiêu"}, "meaning": {"<b>đo</b> kết quả"}}
	w := an.form("/glossary", in)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/glossary?q=KPI&show=1000#term-") {
		t.Fatalf("add = %d %q %s", w.Code, w.Header().Get("Location"), w.Body)
	}
	id := strings.TrimPrefix(w.Header().Get("Location"), "/glossary?q=KPI&show=1000#term-")
	body := binh.get("/glossary").Body.String()
	for _, want := range []string{"KPI", "chỉ số chính", "chỉ tiêu", "&lt;b&gt;đo&lt;/b&gt; kết quả", `id="term-` + id + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	if strings.Contains(body, "/glossary/form?id="+id) {
		t.Error("another member is offered to edit the term")
	}
	if body := an.get("/glossary?q=chi+tieu").Body.String(); !strings.Contains(body, "/glossary/form?id="+id) {
		t.Error("the author does not find the term by a spelling, or cannot edit it")
	}
	if body := an.get("/glossary?q=khongco").Body.String(); strings.Contains(body, `id="term-`) {
		t.Error("the search does not filter")
	}
	if w := binh.form("/glossary/"+id, in); w.Code != http.StatusForbidden {
		t.Errorf("another member edits = %d", w.Code)
	}
	if w := binh.form("/glossary/"+id+"/delete", url.Values{}); w.Code != http.StatusForbidden {
		t.Errorf("another member deletes = %d", w.Code)
	}
	dup := binh.form("/glossary", url.Values{"term": {"CHỈ TIÊU"}, "spellings": {"chỉ Tiêu"}, "meaning": {"giữ lại chữ này"}})
	if body := dup.Body.String(); dup.Code != http.StatusBadRequest || !strings.Contains(body, `role="alert"`) || !strings.Contains(body, `href="/glossary?q=KPI&amp;show=1000#term-`+id+`"`) || !strings.Contains(body, "giữ lại chữ này") {
		t.Errorf("duplicate = %d %s", dup.Code, body)
	}
	if body := binh.get("/glossary/form", "HX-Request", "true").Body.String(); strings.Contains(body, "<html") || !strings.Contains(body, `action="/glossary"`) {
		t.Errorf("the dialog gets %s", body)
	}
	if w := binh.form("/glossary", url.Values{"term": {"x"}, "meaning": {"y"}}); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), `role="alert"`) {
		t.Errorf("a refused term without the dialog = %d", w.Code)
	}
	in.Set("meaning", "mới")
	in.Set("version", an.termVersion(id))
	if w := an.form("/glossary/"+id, in); w.Code != http.StatusSeeOther || !strings.Contains(an.get("/glossary").Body.String(), "mới") {
		t.Errorf("save = %d", w.Code)
	}
	if w := an.form("/glossary/"+id+"/delete", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("delete = %d", w.Code)
	}
	if w := an.get("/glossary/form?id=" + id); w.Code != http.StatusNotFound {
		t.Errorf("form of a deleted term = %d", w.Code)
	}
}

func (c client) termField(id, name string) string {
	c.t.Helper()
	_, rest, found := strings.Cut(c.get("/glossary/form?id="+id).Body.String(), `name="`+name+`" value="`)
	if !found {
		c.t.Fatalf("the form carries no %s", name)
	}
	value, _, _ := strings.Cut(rest, `"`)
	return value
}

func (c client) termVersion(id string) string {
	c.t.Helper()
	return c.termField(id, "version")
}

func TestGlossaryRefusesASaveFromAnOldForm(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, an := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin.user, "Kho")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []int64{an.user.ID, admin.user.ID} {
		if err := e.ps.AddWorkspaceMember(ctx, admin.user, ws.ID, id, 0); err != nil {
			t.Fatal(err)
		}
	}
	term, err := e.deps.Glossary.Add(ctx, an.user, glossary.Input{Term: "KPI", Meaning: "bản đầu"})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(term.ID, 10)
	old := url.Values{"term": {"KPI"}, "meaning": {"chữ <i>An</i> gõ"}, "spellings": {"chỉ tiêu"}, "version": {an.termVersion(id)}}
	meaning := "chỉ của Kho"
	if _, err := e.deps.Glossary.Update(ctx, admin.user, term.ID, glossary.Patch{Meaning: &meaning, Workspace: &ws.ID}); err != nil {
		t.Fatal(err)
	}
	refused := func(in url.Values) string {
		t.Helper()
		w := an.form("/glossary/"+id, in)
		if w.Code != http.StatusConflict {
			t.Errorf("save = %d", w.Code)
		}
		if got, err := e.deps.Glossary.Get(ctx, an.user, term.ID); err != nil || got.Meaning != meaning || got.WorkspaceID != ws.ID || len(got.Spellings) != 0 {
			t.Fatalf("the refused save changed the term: %+v %v", got, err)
		}
		return w.Body.String()
	}
	body := refused(old)
	for _, want := range []string{`role="alert"`, `>chỉ của Kho</textarea>`, `" selected>Kho`, "chữ &lt;i&gt;An&lt;/i&gt; gõ", "chỉ tiêu", `name="version" value="` + an.termVersion(id) + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the reopened form lacks %q", want)
		}
	}
	old.Del("version")
	refused(old)
	old.Set("version", an.termVersion(id))
	old.Set("workspace", strconv.FormatInt(ws.ID, 10))
	if w := an.form("/glossary/"+id, old); w.Code != http.StatusSeeOther {
		t.Errorf("save from the reopened form = %d", w.Code)
	}
	if err := e.ps.RemoveWorkspaceMember(ctx, admin.user, ws.ID, an.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	if w := an.form("/glossary/"+id, old); w.Code != http.StatusNotFound || strings.Contains(w.Body.String(), "Kho") {
		t.Errorf("a stale save after leaving the workspace = %d", w.Code)
	}
}

func TestGlossaryFormKeepsALinkItsEditorCannotSee(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, an := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com")
	page := an.create("Trang riêng")
	term, err := e.deps.Glossary.Add(ctx, an.user, glossary.Input{Term: "KPI", Meaning: "x", Page: page.ID})
	if err != nil {
		t.Fatal(err)
	}
	id := strconv.FormatInt(term.ID, 10)
	save := func(c client, in url.Values) string {
		t.Helper()
		in.Set("term", "KPI")
		in.Set("version", c.termVersion(id))
		in.Set("page_was", c.termField(id, "page_was"))
		if w := c.form("/glossary/"+id, in); w.Code != http.StatusSeeOther {
			t.Fatalf("save = %d", w.Code)
		}
		got, err := e.deps.Glossary.Get(ctx, an.user, term.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got.PageID
	}
	if save(admin, url.Values{"meaning": {"y"}}) != page.ID {
		t.Error("a save by someone who cannot see the link removed it")
	}
	open := func() url.Values {
		link := an.termField(id, "page_was")
		return url.Values{"term": {"KPI"}, "meaning": {"z"}, "version": {an.termVersion(id)}, "page": {link}, "page_was": {link}}
	}
	untouched := func(when string, in url.Values) {
		t.Helper()
		if w := an.form("/glossary/"+id, in); w.Code != http.StatusSeeOther {
			t.Errorf("%s: save = %d", when, w.Code)
		}
		if err := e.ps.Restore(ctx, an.user, page.ID, ""); err != nil && !errors.Is(err, pages.ErrNotFound) {
			t.Fatal(err)
		}
		if got, err := e.deps.Glossary.Get(ctx, an.user, term.ID); err != nil || got.PageID != page.ID {
			t.Errorf("%s: the link is gone: %+v %v", when, got, err)
		}
	}
	if err := e.ps.Delete(ctx, an.user, page.ID); err != nil {
		t.Fatal(err)
	}
	in := open()
	if err := e.ps.Restore(ctx, an.user, page.ID, ""); err != nil {
		t.Fatal(err)
	}
	untouched("opened while the page was in the trash", in)
	in = open()
	if err := e.ps.Delete(ctx, an.user, page.ID); err != nil {
		t.Fatal(err)
	}
	untouched("the page went to the trash meanwhile", in)
	if got := save(an, url.Values{"meaning": {"y"}}); got != "" {
		t.Errorf("the author cannot remove the link: %q", got)
	}
}

func TestDeletingAWorkspaceSaysHowManyTermsGoWithIt(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, an := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin.user, "Kho")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, admin.user, ws.ID, an.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	if body := admin.get("/admin/workspaces").Body.String(); strings.Contains(body, "từ điển của không gian") {
		t.Error("a workspace without terms warns about them")
	}
	for _, term := range []string{"kệ kín", "pallet"} {
		if _, err := e.deps.Glossary.Add(ctx, an.user, glossary.Input{Term: term, Meaning: "nghĩa kín", Workspace: ws.ID}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range [][2]string{{"vi", "2 thuật ngữ trong từ điển của không gian"}, {"en", "Glossary terms deleted with it: 2"}} {
		lang, want := c[0], c[1]
		if err := e.store.SetLang(ctx, admin.user.ID, lang); err != nil {
			t.Fatal(err)
		}
		body := admin.get("/admin/workspaces").Body.String()
		if !strings.Contains(body, want) {
			t.Errorf("%s: the question lacks %q", lang, want)
		}
		if strings.Contains(body, "kệ kín") || strings.Contains(body, "nghĩa kín") {
			t.Errorf("%s: an administrator outside the workspace reads its terms", lang)
		}
	}
}

func TestGlossaryIsNotInSitesOrExports(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	p := e.docPage(t, an, "")
	if _, err := e.deps.Glossary.Add(context.Background(), an.user, glossary.Input{Term: "KPI", Meaning: "giải thích nội bộ"}); err != nil {
		t.Fatal(err)
	}
	id := createSiteForm(t, an, "so-tay")
	an.form(siteID(id), url.Values{"title": {"Sổ tay"}, "slug": {"so-tay"}, "nav": {navJSON(t, []pages.SiteNav{{PageID: p.ID, Slug: "tai-lieu"}})}})
	an.form(siteID(id)+"/publish", url.Values{"on": {"1"}})
	site := anon(e.srv, "/s/so-tay/tai-lieu")
	if site.Code != http.StatusOK || !strings.Contains(site.Body.String(), "Tài liệu") {
		t.Fatalf("site = %d", site.Code)
	}
	raw := an.do(http.MethodPost, "/export/pages.zip", nil, "", true).Body.Bytes()
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	copies := map[string]string{"the site": site.Body.String()}
	for _, f := range archive.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(r)
		r.Close()
		if err != nil {
			t.Fatal(err)
		}
		copies[f.Name] = string(data)
	}
	if _, found := copies[p.ID+"/index.html"]; !found {
		t.Fatal("the export lacks the document")
	}
	for name, body := range copies {
		if strings.Contains(body, "data-glossary") || strings.Contains(body, "giải thích nội bộ") {
			t.Errorf("%s holds the glossary", name)
		}
	}
}

func TestGlossaryFormOffersOnlyOwnWorkspaces(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, an := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com")
	mine, err := e.ps.CreateWorkspace(ctx, admin.user, "Kho")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, admin.user, mine.ID, an.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := e.deps.Glossary.Add(ctx, an.user, glossary.Input{Term: "bí mật", Meaning: "chỉ của Kho", Workspace: mine.ID}); err != nil {
		t.Fatal(err)
	}
	ws := strconv.FormatInt(mine.ID, 10)
	if body := an.get("/glossary/form?workspace=" + ws + "&term=%22%3Cx%3E").Body.String(); !strings.Contains(body, `<option value="`+ws+`" selected>Kho`) || !strings.Contains(body, `value="&#34;&lt;x&gt;"`) {
		t.Errorf("the form is not filled in: %s", body)
	}
	if body := admin.get("/glossary/form?workspace=" + ws).Body.String(); strings.Contains(body, "Kho") {
		t.Error("an administrator outside the workspace is offered it")
	}
	for _, path := range []string{"/glossary", "/glossary?ws=" + ws, "/glossary?q=mat"} {
		if body := an.get(path).Body.String(); !strings.Contains(body, "chỉ của Kho") {
			t.Errorf("%s: the member does not see the term", path)
		}
		if body := admin.get(path).Body.String(); strings.Contains(body, "chỉ của Kho") {
			t.Errorf("%s: someone outside the workspace sees the term", path)
		}
	}
	if body := an.get("/glossary?ws=team").Body.String(); strings.Contains(body, "chỉ của Kho") {
		t.Error("the filter for the whole team shows a workspace term")
	}
}

func TestGlossaryReachesOnlyTheReaderOfADocument(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, an, binh := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin.user, "Kho")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, admin.user, ws.ID, an.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	p, secret := e.docPage(t, an, ""), an.create("Trang riêng")
	if err := e.ps.MoveToWorkspace(ctx, an.user, p.ID, ws.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := e.ps.SetShare(ctx, an.user, p.ID, binh.user.Email, pages.RoleView); err != nil {
		t.Fatal(err)
	}
	for _, in := range []glossary.Input{{Term: "KPI", Meaning: "của đội", Page: secret.ID}, {Term: "kệ", Meaning: "của Kho", Workspace: ws.ID}} {
		if _, err := e.deps.Glossary.Add(ctx, an.user, in); err != nil {
			t.Fatal(err)
		}
	}
	attr := `data-glossary="/a/` + p.ID + `/glossary"`
	if body := an.get("/a/" + p.ID).Body.String(); !strings.Contains(body, attr) || strings.Contains(body, "của đội") {
		t.Error("the document does not say where its terms are, or carries them itself")
	}
	if got := an.glossary(t, p.ID); !got.On || len(got.Terms) != 2 || got.Terms[0].Place != "Kho" || got.Terms[1].Page == nil || got.Terms[1].Page.Title != "Trang riêng" {
		t.Errorf("a member of the workspace gets %+v", got)
	}
	if got := binh.glossary(t, p.ID); len(got.Terms) != 1 || got.Terms[0].Term != "KPI" || got.Terms[0].Page != nil {
		t.Errorf("a reader outside the workspace gets %+v", got)
	}
	if raw := an.get("/a/" + p.ID + "/glossary").Body.String(); strings.Contains(raw, "example.com") || strings.Contains(strings.ToLower(raw), "author") {
		t.Errorf("the answer names people: %s", raw)
	}
	if err := e.ps.RemoveWorkspaceMember(ctx, admin.user, ws.ID, an.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	if got := an.glossary(t, p.ID); len(got.Terms) != 1 {
		t.Errorf("after leaving the workspace: %+v", got)
	}
	if w := e.login(t, "cuong@example.com").get("/a/" + p.ID + "/glossary"); w.Code != http.StatusNotFound {
		t.Errorf("without access to the page = %d", w.Code)
	}
	if w := binh.form("/settings/glossary", url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/glossary" {
		t.Errorf("switch off = %d", w.Code)
	}
	if got := binh.glossary(t, p.ID); got.On || len(got.Terms) != 0 {
		t.Errorf("switched off: %+v", got)
	}
	if body := binh.get("/glossary").Body.String(); strings.Contains(body, `name="on" value="1" checked`) {
		t.Error("the switch does not show that it is off")
	}
	binh.form("/settings/glossary", url.Values{"on": {"1"}})
	if !binh.glossary(t, p.ID).On {
		t.Error("the switch does not go back on")
	}
}

func TestGlossaryAnswersUnchangedUntilTheReaderMaySeeSomethingElse(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	admin, an := e.login(t, testCfg.AdminEmail), e.login(t, "an@example.com")
	ws, err := e.ps.CreateWorkspace(ctx, admin.user, "Kho")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.ps.AddWorkspaceMember(ctx, admin.user, ws.ID, an.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	p := e.docPage(t, an, "")
	if err := e.ps.MoveToWorkspace(ctx, an.user, p.ID, ws.ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.deps.Glossary.Add(ctx, an.user, glossary.Input{Term: "kệ", Meaning: "của Kho", Workspace: ws.ID}); err != nil {
		t.Fatal(err)
	}
	path := "/a/" + p.ID + "/glossary"
	tag := an.get(path).Header().Get("ETag")
	if w := an.get(path, "If-None-Match", tag); tag == "" || w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("unchanged = %d, tag %q, %d bytes", w.Code, tag, w.Body.Len())
	}
	if err := e.ps.RemoveWorkspaceMember(ctx, admin.user, ws.ID, an.user.ID, 0); err != nil {
		t.Fatal(err)
	}
	if w := an.get(path, "If-None-Match", tag); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "của Kho") {
		t.Errorf("after leaving the workspace = %d %s", w.Code, w.Body)
	}
	if w := admin.get(path, "If-None-Match", tag); w.Code != http.StatusNotFound {
		t.Errorf("someone who cannot open the page = %d", w.Code)
	}
}

func TestGlossaryStaysAwayFromOthers(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	an := e.login(t, "an@example.com")
	p := e.docPage(t, an, "")
	if _, err := e.deps.Glossary.Add(ctx, an.user, glossary.Input{Term: "KPI", Meaning: "giải thích nội bộ"}); err != nil {
		t.Fatal(err)
	}
	tok, err := e.ps.EnablePublicLink(ctx, an.user, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if body := newVisitor(e.srv, "203.0.113.9").send(http.MethodGet, "/p/"+tok, nil).Body.String(); strings.Contains(body, "data-glossary") || strings.Contains(body, "giải thích nội bộ") {
		t.Error("the public page knows the glossary")
	}
	if err := e.ps.InviteGuest(ctx, an.user, p.ID, "guest@out.test", "view", time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "guest@out.test")
	if body := guest.get("/a/" + p.ID).Body.String(); strings.Contains(body, "data-glossary") || strings.Contains(body, `href="/glossary"`) {
		t.Error("a guest's page points at the glossary")
	}
	for _, path := range []string{"/glossary", "/glossary/form", "/a/" + p.ID + "/glossary"} {
		if w := guest.get(path); w.Code != http.StatusNotFound {
			t.Errorf("guest %s = %d", path, w.Code)
		}
	}
	files := templates.Shell(doc.Kind.Name, "Tài liệu mới", nil)
	if _, err := e.ps.NewVersion(ctx, an.user, p.ID, 1, files, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.db.Exec(`UPDATE pages SET live_kind = 'doc' WHERE id = ?`, p.ID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(an.get("/a/"+p.ID).Body.String(), "data-glossary") {
		t.Error("the new version is not given the glossary")
	}
	if body := an.get("/a/" + p.ID + "?v=1").Body.String(); strings.Contains(body, "data-glossary") {
		t.Error("an old version is given the glossary")
	}
	for name, page := range map[string]pages.Page{"a page with its own script": e.docPage(t, an, "<script>1</script>"), "a plain page": an.create("Thường")} {
		if strings.Contains(an.get("/a/"+page.ID).Body.String(), "data-glossary") {
			t.Errorf("%s is given the glossary", name)
		}
	}
}
