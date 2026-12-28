package web

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"teampages/internal/pages"
	"teampages/internal/paths"
)

func (c client) path(t *testing.T, more url.Values) string {
	t.Helper()
	v := url.Values{"title": {"Người <b>mới</b>"}}
	for k, s := range more {
		v[k] = s
	}
	w := c.form("/paths", v)
	to := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(to, "/paths/") {
		t.Fatalf("path = %d %q %s", w.Code, to, w.Body)
	}
	return to
}

func (e testEnv) stepIDs(t *testing.T, c client, path string) (out []string) {
	t.Helper()
	p, err := e.deps.Paths.Get(context.Background(), c.user, strings.TrimPrefix(path, "/paths/"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range p.Steps {
		out = append(out, s.ID)
	}
	return out
}

func hasNone(t *testing.T, what, body string, bad ...string) {
	t.Helper()
	for _, s := range bad {
		if strings.Contains(body, s) {
			t.Errorf("%s has %q", what, s)
		}
	}
}

func TestReadingPathScreens(t *testing.T) {
	e := newTestEnv(t)
	an, binh, chi := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com")
	one, two, shut := an.create("Trang <i>một</i>"), an.create("Trang hai"), an.create("Trang kín")
	e.share(t, an, one.ID, pages.RoleView, binh)
	e.share(t, an, two.ID, pages.RoleView, binh)
	lacksNone(t, "the empty list", an.get("/paths").Body.String(), `href="/paths/new"`)
	lacksNone(t, "the form", an.get("/paths/new").Body.String(), `name="title"`, one.ID, "Trang &lt;i&gt;một&lt;/i&gt;")
	path := an.path(t, url.Values{"step": {"p:" + one.ID, "p:" + shut.ID, "p:" + two.ID}, "note_p:" + one.ID: {"Đọc <u>kỹ</u>"}, "note_p:" + shut.ID: {"ghi chú kín"}})
	author := an.get(path).Body.String()
	lacksNone(t, "the author's screen", author, "Người &lt;b&gt;mới&lt;/b&gt;", "Đọc &lt;u&gt;kỹ&lt;/u&gt;", "Trang kín", path+"/assign", path+"/edit", path+"/delete", path+"/leads", `value="`+idOf(binh)+`"`)
	due := time.Now().UTC().AddDate(0, 0, 7).Format(time.DateOnly)
	pick := url.Values{"people": {idOf(binh)}, "due": {due}}
	w := an.form(path+"/assign", pick)
	if w.Code != http.StatusConflict {
		t.Fatalf("check = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "the question", w.Body.String(), "Trang kín", "binh@example.com", `name="confirm" value="1"`, `name="due" value="`+due+`"`)
	if strings.Contains(binh.get("/my-work").Body.String(), path) {
		t.Error("assigned before the author agreed")
	}
	pick.Set("confirm", "1")
	if w := an.form(path+"/assign", pick); w.Code != http.StatusSeeOther || w.Header().Get("Location") != path {
		t.Fatalf("assign = %d %s", w.Code, w.Body)
	}
	lacksNone(t, "the author's screen", an.get(path).Body.String(), "0/2", path+"/people/"+idOf(binh)+"/remove")

	steps := e.stepIDs(t, an, path)
	screens := map[string]string{"path": binh.get(path).Body.String(), "list": binh.get("/paths").Body.String(), "my work": binh.get("/my-work").Body.String(), "activity": binh.get("/activity").Body.String(), "bar": binh.get("/a/" + one.ID).Body.String()}
	for name, body := range screens {
		hasNone(t, name, body, "Trang kín", shut.ID, "ghi chú kín")
		lacksNone(t, name, body, path)
	}
	mine := screens["path"]
	lacksNone(t, "the person's screen", mine, "Bạn chưa mở được trang này", path+"/steps/"+steps[1]+"/ask", path+"/steps/"+steps[0]+"/read", "/a/"+one.ID+"?path=")
	hasNone(t, "the person's screen", mine, path+"/steps/"+steps[1]+"/read", path+"/assign", path+"/edit", "chi@example.com", `action="`+path+`/delete"`)

	other := chi.get(path).Body.String()
	lacksNone(t, "someone else's screen", other, "Người &lt;b&gt;mới&lt;/b&gt;")
	hasNone(t, "someone else's screen", other, "binh", "an@example.com", "một&lt;", "Trang hai", "Trang kín", one.ID, two.ID, shut.ID, path+"/assign", `/read"`)

	if w := binh.form(path+"/steps/"+steps[0]+"/read", url.Values{"read": {"1"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != path {
		t.Errorf("tick = %d %q", w.Code, w.Header().Get("Location"))
	}
	lacksNone(t, "the author's screen", an.get(path).Body.String(), "1/2")
	if w := binh.form(path+"/steps/"+steps[1]+"/read", url.Values{"read": {"1"}}); w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "kín") {
		t.Errorf("tick of a closed step = %d", w.Code)
	}
	w = binh.form(path+"/steps/"+steps[1]+"/ask", url.Values{})
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), path) || strings.Contains(w.Header().Get("Location"), shut.ID) {
		t.Errorf("ask = %d %q", w.Code, w.Header().Get("Location"))
	}
	hasNone(t, "the answer to asking", binh.get(w.Header().Get("Location")).Body.String(), "Trang kín", shut.ID)
	if n := len(an.accessRequests(shut.ID)); n != 1 {
		t.Errorf("%d requests reached the owner", n)
	}
	for _, x := range []string{"/assign", "/leads", "/delete", "/people/" + idOf(binh) + "/remove", ""} {
		if w := chi.form(path+x, url.Values{"title": {"x"}, "people": {idOf(chi)}}); w.Code != http.StatusForbidden {
			t.Errorf("someone else posts %q = %d", x, w.Code)
		}
	}
	if w := chi.get(path + "/edit"); w.Code != http.StatusForbidden {
		t.Errorf("someone else opens the editor = %d", w.Code)
	}
	if w := an.form(path+"/leads", url.Values{"people": {idOf(chi)}}); w.Code != http.StatusSeeOther {
		t.Errorf("leads = %d %s", w.Code, w.Body)
	}
	lead := chi.get(path).Body.String()
	lacksNone(t, "the screen of one in charge", lead, "binh", path+"/assign")
	hasNone(t, "the screen of one in charge", lead, "một&lt;", "Trang hai", "Trang kín", one.ID, two.ID, shut.ID, path+"/leads")
	if w := an.form(path+"/people/"+idOf(binh)+"/remove", url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("remove = %d", w.Code)
	}
	hasNone(t, "the page of someone taken off", binh.get("/a/"+one.ID).Body.String(), path)
	if w := an.form(path+"/delete", url.Values{}); w.Code != http.StatusSeeOther || an.get(path).Code != http.StatusNotFound {
		t.Errorf("delete = %d", w.Code)
	}
}

func TestTheStepEditorKeepsWhatWasTypedUntilItIsSaved(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	one, two, other := an.create("Trang một"), an.create("Trang hai"), binh.create("Của Bình")
	draft := url.Values{"title": {"Nháp"}, "note": {"ghi chú"}, "step": {"p:" + one.ID}, "note_p:" + one.ID: {"giữ lại"}, "do": {"add"}, "add": {two.ID}}
	w := an.form("/paths", draft)
	body := w.Body.String()
	if w.Code != http.StatusOK {
		t.Fatalf("add a step = %d %s", w.Code, body)
	}
	lacksNone(t, "the draft", body, `value="Nháp"`, "giữ lại", `name="step" value="p:`+one.ID+`"`, `name="step" value="p:`+two.ID+`"`)
	if strings.Index(body, "p:"+one.ID) > strings.Index(body, "p:"+two.ID) {
		t.Error("the new step is not last")
	}
	if got := an.get("/paths").Body.String(); strings.Contains(got, "Nháp") {
		t.Error("a draft was saved")
	}
	both := url.Values{"title": {"Nháp"}, "step": {"p:" + one.ID, "p:" + two.ID}}
	both.Set("do", "down:0")
	body = an.form("/paths", both).Body.String()
	if strings.Index(body, "p:"+two.ID) > strings.Index(body, "p:"+one.ID) {
		t.Error("moving down changes nothing")
	}
	both.Set("do", "remove:0")
	hasNone(t, "the draft without the first", an.form("/paths", both).Body.String(), `value="p:`+one.ID+`"`)
	both.Set("do", "add")
	both.Set("add_link", testCfg.AppOrigin+"/a/"+other.ID)
	w = an.form("/paths", both)
	if w.Code != http.StatusBadRequest || strings.Contains(w.Body.String(), "Của Bình") {
		t.Errorf("adding a page of someone else = %d", w.Code)
	}
	both.Del("do")
	both.Del("add_link")
	path := an.path(t, both)
	edit := an.get(path + "/edit").Body.String()
	version := regexp.MustCompile(`name="version" value="(\d+)"`).FindStringSubmatch(edit)
	if version == nil {
		t.Fatalf("no version in %s", edit)
	}
	steps := e.stepIDs(t, an, path)
	change := url.Values{"title": {"Mới"}, "version": version[1:], "step": {"s:" + steps[1], "s:" + steps[0]}, "note_s:" + steps[1]: {"x"}, "note_s:" + steps[0]: {"ghi chú kín"}}
	if w := an.form(path, change); w.Code != http.StatusSeeOther {
		t.Fatalf("save = %d %s", w.Code, w.Body)
	}
	if got := e.stepIDs(t, an, path); got[0] != steps[1] || got[1] != steps[0] {
		t.Errorf("order = %v", got)
	}
	change.Set("title", "Muộn")
	w = an.form(path, change)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), `value="Muộn"`) || strings.Contains(an.get(path).Body.String(), "Muộn") {
		t.Errorf("a late save = %d", w.Code)
	}
	if err := e.ps.Delete(context.Background(), an.user, one.ID); err != nil {
		t.Fatal(err)
	}
	edit = an.get(path + "/edit").Body.String()
	lacksNone(t, "the editor with a page in the trash", edit, "Bạn chưa mở được trang này", `value="s:`+steps[0]+`"`)
	hasNone(t, "the editor with a page in the trash", edit, "Trang một", "ghi chú kín")
	version = regexp.MustCompile(`name="version" value="(\d+)"`).FindStringSubmatch(edit)
	change = url.Values{"title": {"Mới"}, "version": version[1:], "step": {"s:" + steps[0], "s:" + steps[1]}, "note_s:" + steps[1]: {"y"}}
	if w := an.form(path, change); w.Code != http.StatusSeeOther {
		t.Errorf("save with a hidden step = %d %s", w.Code, w.Body)
	}
	var note string
	if err := e.db.QueryRow(`SELECT note FROM path_steps WHERE id = ?`, steps[0]).Scan(&note); err != nil || note != "ghi chú kín" {
		t.Errorf("the note of the hidden step = %q %v", note, err)
	}
}

func TestTheReadingPathBarOnAPage(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	one, two, three := an.create("Trang một"), an.create("Trang hai"), an.create("Trang ba")
	for _, p := range []pages.Page{one, two, three} {
		e.share(t, an, p.ID, pages.RoleView, binh)
	}
	path := an.path(t, url.Values{"step": {"p:" + one.ID, "p:" + two.ID, "p:" + three.ID}})
	id := strings.TrimPrefix(path, "/paths/")
	if w := an.form(path+"/assign", url.Values{"people": {idOf(binh)}}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Body)
	}
	const bar = `id="path-bar"`
	body := binh.get("/a/" + two.ID).Body.String()
	lacksNone(t, "the page of someone on the path", body, bar, "/a/"+one.ID+"?path="+id, "/a/"+three.ID+"?path="+id, "2/3")
	if frame, at := strings.Index(body, `class="view-frame`), strings.Index(body, bar); at < frame || at > strings.Index(body, "<iframe") {
		t.Error("the bar is not above the page in its frame")
	}
	hasNone(t, "the author's page", an.get("/a/"+two.ID).Body.String(), bar)

	first := binh.get("/a/" + one.ID).Body.String()
	lacksNone(t, "the first page", first, bar, "/a/"+two.ID+"?path="+id)
	step := e.stepIDs(t, an, path)[1]
	tick := path + "/steps/" + step + "/read"
	w := binh.swap(tick, url.Values{"read": {"1"}, "from": {"page"}})
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), bar) || !strings.Contains(w.Body.String(), `name="read" value="0"`) || strings.Contains(w.Body.String(), "<html") {
		t.Errorf("tick in the bar = %d %s", w.Code, w.Body)
	}
	if w := binh.form(tick, url.Values{"read": {"0"}, "from": {"page"}}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/a/"+two.ID+"?path="+id {
		t.Errorf("tick without scripts = %d %q", w.Code, w.Header().Get("Location"))
	}
	if err := e.ps.Delete(context.Background(), an.user, one.ID); err != nil {
		t.Fatal(err)
	}
	hasNone(t, "the bar after a page went to the trash", binh.get("/a/"+two.ID).Body.String(), one.ID)
	if _, err := e.ps.NewVersion(context.Background(), an.user, two.ID, 1, []pages.File{{Path: "index.html", Data: []byte("v2")}}, nil); err != nil {
		t.Fatal(err)
	}
	hasNone(t, "an old version", binh.get("/a/"+two.ID+"?v=1").Body.String(), bar)
}

func TestReadingPathsForGuestsAndAWorkspace(t *testing.T) {
	e := newTestEnv(t)
	an, binh, admin := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "admin@x.com")
	ctx := context.Background()
	boss := admin.user
	boss.IsAdmin = true
	ws, err := e.ps.CreateWorkspace(ctx, boss, "Kho")
	if err == nil {
		err = e.ps.AddWorkspaceMember(ctx, boss, ws.ID, an.user.ID, 0)
	}
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.deps.Paths.Create(ctx, an.user, paths.Input{Title: "Chỉ kho", Workspace: ws.ID, Steps: []paths.StepInput{{PageID: an.create("T").ID}}})
	if err != nil {
		t.Fatal(err)
	}
	lacksNone(t, "a member's list", an.get("/paths").Body.String(), "Chỉ kho", "Kho")
	hasNone(t, "the people to choose", an.get(p.Path()).Body.String(), "binh@example.com", "admin@x.com")
	for _, c := range []client{binh, admin} {
		hasNone(t, "the list of someone outside", c.get("/paths").Body.String(), "Chỉ kho")
		for _, tail := range []string{"", "/edit"} {
			hidden, none := c.get(p.Path()+tail), c.get("/paths/NOPE"+tail)
			if hidden.Code != http.StatusNotFound || none.Code != http.StatusNotFound || strings.Contains(hidden.Body.String(), "Chỉ kho") {
				t.Errorf("%s = %d, none = %d", tail, hidden.Code, none.Code)
			}
		}
	}
	if err := e.ps.InviteGuest(ctx, an.user, an.create("Mời").ID, "khach@ngoai.example", "view", time.Now().AddDate(0, 0, 5)); err != nil {
		t.Fatal(err)
	}
	guest := e.loginGuest(t, "khach@ngoai.example")
	for _, x := range []string{"/paths", "/paths/new", p.Path()} {
		if w := guest.get(x); w.Code != http.StatusNotFound {
			t.Errorf("a guest opens %s: %d", x, w.Code)
		}
	}
	hasNone(t, "a guest's home", guest.get("/").Body.String(), `href="/paths"`)
	hasNone(t, "the people to choose", an.get(an.path(t, nil)).Body.String(), "khach@ngoai.example")
}

func TestReadingPathsInEnglishAndOnAPublicPage(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	page := an.create("Notes")
	path := an.path(t, url.Values{"title": {"Start here"}, "step": {"p:" + page.ID}})
	if w := an.form(path+"/assign", url.Values{"people": {idOf(an)}}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Body)
	}
	if err := e.store.SetLang(context.Background(), an.user.ID, "en"); err != nil {
		t.Fatal(err)
	}
	english := func(at string) string { return an.get(at).Body.String() }
	lacksNone(t, "the English list", english("/paths"), "Reading paths", "Start here", "New path", "0/1 steps")
	lacksNone(t, "the English path", english(path), "Your progress", "Assign this path")
	lacksNone(t, "the English form", english(path+"/edit"), "Add step", "Name of the path")
	lacksNone(t, "the English work list", english("/my-work"), "Reading path", "Start here", path)
	lacksNone(t, "the English page", english("/a/"+page.ID), `aria-label="Reading path: Start here"`)
	lacksNone(t, "the English help", english("/help/reading-paths"), "Read along a path")
	token, err := e.ps.EnablePublicLink(context.Background(), an.user, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	w := an.get("/p/" + token)
	if w.Code != http.StatusOK {
		t.Fatalf("public page = %d", w.Code)
	}
	hasNone(t, "the public page", w.Body.String(), "path-bar", "Start here", path)
}

func TestTheBarOfAPageOnTwoPaths(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	one, two := an.create("Một"), an.create("Hai")
	first := an.path(t, url.Values{"title": {"Thứ nhất"}, "step": {"p:" + one.ID, "p:" + two.ID}})
	second := an.path(t, url.Values{"title": {"Thứ hai"}, "step": {"p:" + two.ID}})
	for _, p := range []string{first, second} {
		if w := an.form(p+"/assign", url.Values{"people": {idOf(an)}}); w.Code != http.StatusSeeOther {
			t.Fatal(w.Body)
		}
	}
	for _, p := range []string{first, second} {
		body := an.get("/a/" + two.ID + "?path=" + strings.TrimPrefix(p, "/paths/")).Body.String()
		lacksNone(t, "the page on two paths", body, `href="`+p+`"`, "còn nằm trong 1 lộ trình khác", ">+1</a>")
	}
	unknown := an.get("/a/" + two.ID + "?path=%22%3E%3Cb%3E")
	if unknown.Code != http.StatusOK || !strings.Contains(unknown.Body.String(), `id="path-bar"`) || strings.Contains(unknown.Body.String(), `path="><b>`) {
		t.Errorf("an unknown path in the address = %d", unknown.Code)
	}
}

func posted(t *testing.T, body string) url.Values {
	t.Helper()
	out := url.Values{}
	for _, m := range regexp.MustCompile(`name="(version|had|step|quiz_box|title|note_[^"]*)" value="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		out.Add(m[1], m[2])
	}
	for _, m := range regexp.MustCompile(`(?s)<textarea name="(note[^"]*)"[^>]*>([^<]*)</textarea>`).FindAllStringSubmatch(body, -1) {
		out.Add(m[1], m[2])
	}
	for _, m := range regexp.MustCompile(`name="quiz" value="([^"]*)" checked`).FindAllStringSubmatch(body, -1) {
		out.Add("quiz", m[1])
	}
	return out
}

func (e testEnv) quizOf(t *testing.T, c client, title string) pages.Page {
	t.Helper()
	p := c.create(title)
	for _, q := range []string{`UPDATE pages SET live_kind = 'form' WHERE id = ?`, `INSERT INTO form_quizzes(form_id, pass, reveal, answers) VALUES (?, 50, 'pass', '[]')`} {
		if _, err := e.db.Exec(q, p.ID); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestWhatTheEditorDidNotShowIsNeverChanged(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	quiz, other := e.quizOf(t, an, "Bài"), an.create("Khác")
	yes, note := true, "đọc kỹ\nhai dòng\n"+strings.Repeat("x", paths.MaxNote-16)
	p, err := e.deps.Paths.Create(t.Context(), an.user, paths.Input{Title: "P", Steps: []paths.StepInput{{PageID: quiz.ID, Quiz: &yes, Note: &note}, {PageID: other.ID, Note: &note}}})
	if err != nil {
		t.Fatal(err)
	}
	stored := func(what string) {
		t.Helper()
		got, err := e.deps.Paths.Get(t.Context(), an.user, p.ID)
		if err != nil || len(got.Steps) != 2 || got.Steps[0].Note != note || !got.Steps[0].Quiz || got.Steps[1].Note != note {
			t.Errorf("%s: %+v %v", what, got.Steps, err)
		}
	}
	save := func(what string, v url.Values) {
		t.Helper()
		if w := an.form(p.Path(), v); w.Code != http.StatusSeeOther {
			t.Fatalf("%s = %d %s", what, w.Code, w.Body)
		}
		stored(what)
	}
	untouched := posted(t, an.get(p.Path()+"/edit").Body.String())
	for name, v := range untouched {
		for i := range v {
			untouched[name][i] = strings.ReplaceAll(v[i], "\n", "\r\n")
		}
	}
	save("nothing typed", untouched)
	if err := e.ps.Delete(t.Context(), an.user, quiz.ID); err != nil {
		t.Fatal(err)
	}
	draft := posted(t, an.get(p.Path()+"/edit").Body.String())
	if err := e.ps.Restore(t.Context(), an.user, quiz.ID, ""); err != nil {
		t.Fatal(err)
	}
	draft.Set("do", "up:1")
	again := posted(t, an.form(p.Path(), draft).Body.String())
	draft.Del("do")
	save("a step that opened meanwhile", draft)
	again.Set("do", "up:1")
	again = posted(t, an.form(p.Path(), again).Body.String())
	again.Set("version", strconv.FormatInt(p.Version+2, 10))
	save("a step that opened between two clicks", again)
}

func TestAPageThatClosedMeanwhileStaysInTheForm(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	kept, shut := an.create("Trang hai"), binh.create("Của Bình")
	e.share(t, binh, shut.ID, pages.RoleView, an)
	draft := url.Values{"title": {"Nháp"}, "step": {"p:" + shut.ID, "p:" + kept.ID}, "note_p:" + shut.ID: {"một"}, "note_p:" + kept.ID: {"hai"}}
	if err := e.ps.RemoveShare(t.Context(), binh.user, shut.ID, an.user.Email); err != nil {
		t.Fatal(err)
	}
	w := an.form("/paths", draft)
	body := w.Body.String()
	if w.Code != http.StatusBadRequest {
		t.Fatalf("save = %d %s", w.Code, body)
	}
	lacksNone(t, "the refusal", body, "bạn chưa mở được trang này", `value="p:`+shut.ID+`"`, `value="p:`+kept.ID+`"`, "hai</textarea>")
	hasNone(t, "the refusal", body, "Của Bình")
	lacksNone(t, "the refusal", body, `name="note_p:`+shut.ID+`" value="một"`)
}

func TestALatePathKeepsTheStepsSomeoneElseAdded(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	one, two, three := an.create("Một"), an.create("Hai"), an.create("Ba")
	path := an.path(t, url.Values{"step": {"p:" + one.ID, "p:" + two.ID}})
	draft := posted(t, an.get(path+"/edit").Body.String())
	id := strings.TrimPrefix(path, "/paths/")
	steps := e.stepIDs(t, an, path)
	if _, err := e.deps.Paths.Update(t.Context(), an.user, id, paths.Patch{Steps: []paths.StepInput{{ID: steps[0]}, {ID: steps[1]}, {PageID: three.ID}}}); err != nil {
		t.Fatal(err)
	}
	draft["step"] = draft["step"][1:]
	w := an.form(path, draft)
	if w.Code != http.StatusConflict {
		t.Fatalf("late save = %d", w.Code)
	}
	if w := an.form(path, posted(t, w.Body.String())); w.Code != http.StatusSeeOther {
		t.Fatalf("second save = %d %s", w.Code, w.Body)
	}
	if got := e.stepIDs(t, an, path); len(got) != 2 || got[0] != steps[1] {
		t.Errorf("steps = %v, had %v", got, steps)
	}
}

func TestFiftyLongNotesCanBeSaved(t *testing.T) {
	e := newTestEnv(t)
	an := e.login(t, "an@example.com")
	long := strings.Repeat("ế", paths.MaxNote)
	v := url.Values{"title": {"Dài"}, "note": {long}}
	for i := range paths.MaxSteps {
		key := "p:" + an.create(strconv.Itoa(i)).ID
		v.Add("step", key)
		v.Set("note_"+key, long)
	}
	path := an.path(t, v)
	change := posted(t, an.get(path+"/edit").Body.String())
	change.Set("note", long+"x")
	w := an.form(path, change)
	if w.Code != http.StatusBadRequest || strings.Count(w.Body.String(), long) != paths.MaxSteps+1 {
		t.Errorf("a note that is too long = %d", w.Code)
	}
	change.Set("note", "ngắn")
	if w := an.form(path, change); w.Code != http.StatusSeeOther {
		t.Errorf("save = %d", w.Code)
	}
	if w := an.form(path+"/leads", url.Values{"people": {strings.Repeat("1", 100<<10)}}); w.Code < 400 {
		t.Errorf("another form takes a large body: %d", w.Code)
	}
}

func TestOnlyThePersonShowsWhatTheyHadDone(t *testing.T) {
	e := newTestEnv(t)
	an, binh := e.login(t, "an@example.com"), e.login(t, "binh@example.com")
	quiz := e.quizOf(t, an, "Bài")
	e.share(t, an, quiz.ID, pages.RoleView, binh)
	if _, err := e.db.Exec(`INSERT INTO form_quiz_results(form_id, user_id, created_at, given, marks, status, score, max, key_rev) VALUES (?, ?, 1, '{}', '[]', 'passed', 0, 1, 1)`, quiz.ID, binh.user.ID); err != nil {
		t.Fatal(err)
	}
	yes := true
	p, err := e.deps.Paths.Create(t.Context(), an.user, paths.Input{Title: "P", Steps: []paths.StepInput{{PageID: quiz.ID, Quiz: &yes}}})
	if err != nil {
		t.Fatal(err)
	}
	if w := an.form(p.Path()+"/assign", url.Values{"people": {idOf(binh)}}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Body)
	}
	const button = "Cho người phụ trách thấy phần đã xong trước đây"
	author := an.get(p.Path()).Body.String()
	lacksNone(t, "the author's screen", author, "0/1")
	hasNone(t, "the author's screen", author, button, "1/1", p.Path()+"/show")
	mine := binh.get(p.Path()).Body.String()
	lacksNone(t, "the person's screen", mine, "1/1", button, p.Path()+"/show", "kể cả bài chấm điểm đã đạt", `an@example.com`)
	if w := an.form(p.Path()+"/show", url.Values{"version": {"1"}}); w.Code != http.StatusForbidden {
		t.Errorf("the author shows it = %d", w.Code)
	}
	list := mine[strings.Index(mine, p.Path()+"/show"):strings.Index(mine, button)]
	lacksNone(t, "what the click shows", list, ">Bài<", `name="step" value="`+p.Steps[0].ID+`"`)
	if _, err := e.deps.Paths.Update(t.Context(), an.user, p.ID, paths.Patch{Steps: []paths.StepInput{{ID: p.Steps[0].ID}, {PageID: an.create("Mới").ID}}}); err != nil {
		t.Fatal(err)
	}
	late := binh.form(p.Path()+"/show", posted(t, list))
	if late.Code != http.StatusConflict {
		t.Errorf("a click on an old screen = %d", late.Code)
	}
	list = late.Body.String()
	lacksNone(t, "the refused click", list, `role="alert"`, "lộ trình vừa được thay đổi, hãy đọc lại rồi thử lần nữa", ">Bài<", button)
	hasNone(t, "the author's screen", an.get(p.Path()).Body.String(), "1/1")
	if w := binh.form(p.Path()+"/show", posted(t, list)); w.Code != http.StatusSeeOther || w.Header().Get("Location") != p.Path() {
		t.Errorf("show = %d", w.Code)
	}
	lacksNone(t, "the author's screen", an.get(p.Path()).Body.String(), "1/1")
	hasNone(t, "the person's screen", binh.get(p.Path()).Body.String(), button)
	if w := an.form(p.Path()+"/people/"+idOf(binh)+"/remove", url.Values{}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	body := binh.get("/activity").Body.String()
	lacksNone(t, "the activity of someone taken off", body, "nay bạn không còn trong lộ trình đó")
	hasNone(t, "the activity of someone taken off", body, p.ID, `href=""`)
}

func TestTheAssignFormSaysWhoWasLeftOutAndWhatWasNotChecked(t *testing.T) {
	e := newTestEnv(t)
	an, binh, chi, admin := e.login(t, "an@example.com"), e.login(t, "binh@example.com"), e.login(t, "chi@example.com"), e.login(t, "admin@x.com")
	boss := admin.user
	boss.IsAdmin = true
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ws, err := e.ps.CreateWorkspace(t.Context(), boss, "Kho")
	must(err)
	must(e.ps.AddWorkspaceMember(t.Context(), boss, ws.ID, an.user.ID, 0))
	must(e.ps.AddWorkspaceMember(t.Context(), boss, ws.ID, binh.user.ID, 0))
	g, err := e.ps.CreateGroup(t.Context(), boss, "Nhóm")
	must(err)
	must(e.ps.AddGroupMember(t.Context(), boss, g.ID, binh.user.ID))
	must(e.ps.AddGroupMember(t.Context(), boss, g.ID, chi.user.ID))
	mine, shut := an.create("Của An"), binh.create("Của Bình")
	e.share(t, binh, shut.ID, pages.RoleView, an)
	p, err := e.deps.Paths.Create(t.Context(), an.user, paths.Input{Title: "P", Workspace: ws.ID, Steps: []paths.StepInput{{PageID: mine.ID}, {PageID: shut.ID}}})
	must(err)
	must(e.ps.RemoveShare(t.Context(), binh.user, shut.ID, an.user.Email))
	pick := url.Values{"groups": {strconv.FormatInt(g.ID, 10)}, "due": {time.Now().UTC().AddDate(0, 0, 7).Format(time.DateOnly)}}
	lacksNone(t, "the question", an.form(p.Path()+"/assign", pick).Body.String(), "Số bước chính bạn chưa mở được nên không kiểm tra: 1", "Số người trong nhóm không thấy được lộ trình: 1")
	pick.Set("confirm", "1")
	w := an.form(p.Path()+"/assign", pick)
	if w.Code != http.StatusSeeOther {
		t.Fatal(w.Code)
	}
	lacksNone(t, "the answer", an.get(w.Header().Get("Location")).Body.String(), "Số người trong nhóm không thấy được lộ trình: 1")
	hasNone(t, "the answer", an.get(p.Path()+"?left_out=%3Cb%3E").Body.String(), "Số người trong nhóm không thấy")
	if w := an.form(p.Path()+"/assign", url.Values{"people": {idOf(binh)}, "no_due": {"1"}, "confirm": {"1"}}); w.Code != http.StatusSeeOther {
		t.Fatal(w.Body)
	}
	if got, err := e.deps.Paths.Get(t.Context(), binh.user, p.ID); err != nil || got.Due != "" {
		t.Errorf("day = %q %v", got.Due, err)
	}
}
