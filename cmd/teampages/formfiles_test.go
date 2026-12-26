package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teampages/internal/auth"
	"teampages/internal/live"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
)

const visitA, visitB = "visit-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "visit-bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

const samplePDF = "%PDF-1.7\nhello\n%%EOF"

type fileEnv struct{ approvalEnv }

func newFileEnv(t *testing.T) fileEnv {
	t.Helper()
	e := fileEnv{newApprovalEnv(t)}
	e.fields(`{"cv":{"at":"az1","type":"file","label":"Hồ sơ","kinds":["pdf","text"]},"id2":{"at":"az2","type":"file","label":"Giấy tờ"}}`)
	e.ok(e.app().forms.Sync(e.ctx, e.page.ID))
	return e
}

func (e fileEnv) fields(js string) {
	e.t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal([]byte(js), &m); err != nil {
		e.t.Fatal(err)
	}
	if _, err := e.app().liveSrv.Update(e.ctx, e.owner.ID, e.page.ID, form.Kind.Name, 20, func(int64, []live.Record) ([]live.Op, error) {
		var ops []live.Op
		for id, d := range m {
			ops = append(ops, live.Op{Op: "set", Coll: "fields", ID: id, Data: d})
		}
		return ops, nil
	}); err != nil {
		e.t.Fatal(err)
	}
}

func (e fileEnv) upload(tok, field, name, body, visit, ip string) (int, map[string]any) {
	e.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("visit", visit)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		e.t.Fatal(err)
	}
	_, _ = io.WriteString(fw, body)
	mw.Close()
	req := httptest.NewRequest(http.MethodPost, "http://"+contentHost+"/t/"+tok+"/_live/form-file?field="+field, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	if ip != "" {
		req.RemoteAddr = ip + ":1234"
	}
	rr := httptest.NewRecorder()
	e.app().handler.ServeHTTP(rr, req)
	out := map[string]any{}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return rr.Code, out
}

func (e fileEnv) stored(by auth.User, field, name, body string) string {
	e.t.Helper()
	code, out := e.upload(e.liveTok(by.ID), field, name, body, "", "")
	id, _ := out["id"].(string)
	if code != http.StatusCreated || id == "" {
		e.t.Fatalf("upload %s = %d %v", name, code, out)
	}
	return id
}

func (e fileEnv) body(extra string) string {
	base := strings.TrimSuffix(e.answers("An", "Kỹ thuật"), "}}")
	return base + "," + extra + "}}"
}

func (e fileEnv) sendFile(by auth.User, id string) (int, map[string]any) {
	e.t.Helper()
	return e.post(e.liveTok(by.ID), e.body(fmt.Sprintf(`"cv":[%q]`, id)), "")
}

func (e fileEnv) sent(by auth.User, name, body string) string {
	e.t.Helper()
	id := e.stored(by, "cv", name, body)
	if code, out := e.sendFile(by, id); code != http.StatusCreated {
		e.t.Fatalf("submit = %d %v", code, out)
	}
	return id
}

func (e fileEnv) get(u auth.User, path string) *httptest.ResponseRecorder {
	e.t.Helper()
	r := httptest.NewRequest(http.MethodGet, path, nil)
	r.Host = appHost
	if u.ID != 0 {
		tok, err := e.app().store.CreateSession(e.ctx, u.ID)
		if err != nil {
			e.t.Fatal(err)
		}
		r.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: tok})
	}
	w := httptest.NewRecorder()
	e.app().handler.ServeHTTP(w, r)
	return w
}

func (e fileEnv) download(u auth.User, id string) (int, string, http.Header) {
	e.t.Helper()
	w := e.get(u, "/form-files/"+id)
	if w.Code != http.StatusFound {
		return w.Code, "", w.Header()
	}
	r := httptest.NewRequest(http.MethodGet, w.Header().Get("Location"), nil)
	c := httptest.NewRecorder()
	e.app().handler.ServeHTTP(c, r)
	return c.Code, c.Body.String(), c.Header()
}

func (e fileEnv) sheetID() string { return e.form().Sys.Sheet }

func (e fileEnv) path(id string) string {
	e.t.Helper()
	var dir string
	if err := e.db.QueryRow(`SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&dir); err != nil {
		e.t.Fatal(err)
	}
	return filepath.Join(filepath.Dir(dir), "pages", e.page.ID, "form-files", id)
}

func (e fileEnv) onDisk(id string) bool {
	e.t.Helper()
	_, err := os.Stat(e.path(id))
	return err == nil
}

func (e fileEnv) exec(q string, args ...any) {
	e.t.Helper()
	if _, err := e.db.Exec(q, args...); err != nil {
		e.t.Fatal(err)
	}
}

func (e fileEnv) sweep() {
	e.t.Helper()
	e.ok(e.app().forms.SweepFiles(e.ctx))
}

func (e fileEnv) age() {
	e.exec(`UPDATE form_files SET created_at = created_at - 90000, claimed_at = claimed_at - 90000, checked_at = checked_at - 90000, missed_at = missed_at - 90000`)
}

func TestFormFileGoesToTheSheetAndOnlyItsReadersOpenIt(t *testing.T) {
	e := newFileEnv(t)
	id := e.sent(e.viewer, "cv.pdf", samplePDF)
	if rows := e.rows(); !strings.Contains(rows, "cv.pdf") || !strings.Contains(rows, "http://"+appHost+"/form-files/"+id) {
		t.Fatalf("sheet = %q", rows)
	}
	code, body, h := e.download(e.owner, id)
	if code != http.StatusOK || body != samplePDF {
		t.Fatalf("owner = %d %q", code, body)
	}
	if d := h.Get("Content-Disposition"); !strings.HasPrefix(d, "attachment") || !strings.Contains(d, "cv.pdf") || h.Get("X-Content-Type-Options") != "nosniff" ||
		h.Get("Content-Type") != "application/octet-stream" || h.Get("Cache-Control") != "no-store" {
		t.Errorf("headers = %v", h)
	}
	for _, u := range []auth.User{e.viewer, e.a} {
		if code, _, _ := e.download(u, id); code != http.StatusNotFound {
			t.Errorf("%s opened it: %d", u.Email, code)
		}
	}
	if w := e.get(auth.User{}, "/form-files/"+id); w.Code == http.StatusFound && strings.Contains(w.Header().Get("Location"), contentHost) {
		t.Error("a signed-out visitor got a link")
	}
	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.sheetID(), e.a.Email, pages.RoleView))
	link := e.get(e.a, "/form-files/"+id).Header().Get("Location")
	if code, body, _ := e.download(e.a, id); code != http.StatusOK || body != samplePDF {
		t.Fatalf("sheet reader = %d %q", code, body)
	}
	list := e.get(e.a, "/a/"+e.sheetID()+"/form-files")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), "/form-files/"+id) || !strings.Contains(list.Body.String(), "Hồ sơ") {
		t.Errorf("file list = %d", list.Code)
	}
	for u, want := range map[auth.User]bool{e.owner: true, e.viewer: false} {
		if got := strings.Contains(e.get(u, "/a/"+e.page.ID).Body.String(), `/form-files"`); got != want {
			t.Errorf("menu link for %s = %v", u.Email, got)
		}
	}
	if w := e.get(e.viewer, "/a/"+e.page.ID+"/form-files"); w.Code != http.StatusNotFound {
		t.Errorf("someone who only fills in the form got the list: %d", w.Code)
	}
	e.ok(e.app().pages.RemoveShare(e.ctx, e.owner, e.sheetID(), e.a.Email))
	w := httptest.NewRecorder()
	e.app().handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, link, nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("a link handed out before the share ended still works: %d", w.Code)
	}
	for _, page := range []string{e.page.ID, e.sheetID()} {
		if list, err := e.app().pages.ListAttachments(e.ctx, e.owner, page); err != nil || len(list) != 0 {
			t.Errorf("attachments of %s = %v, %v", page, list, err)
		}
	}
}

func TestFormFileRefusals(t *testing.T) {
	e := newFileEnv(t)
	tok := e.liveTok(e.viewer.ID)
	big := samplePDF + strings.Repeat("x", pages.MaxFormFileBytes)
	for _, c := range []struct {
		name, field, file, body string
		code                    int
	}{
		{"a kind the question does not take", "cv", "a.png", "\x89PNG\r\n\x1a\n0000", http.StatusBadRequest},
		{"markup called text", "cv", "a.txt", "<html><script>x</script>", http.StatusBadRequest},
		{"a program called PDF", "cv", "a.pdf", "MZ\x00\x01\x02", http.StatusBadRequest},
		{"empty", "cv", "a.txt", "", http.StatusBadRequest},
		{"too large", "cv", "a.pdf", big, http.StatusRequestEntityTooLarge},
		{"no such question", "nope", "a.pdf", samplePDF, http.StatusNotFound},
		{"a question that takes no files", e.field("Họ và tên"), "a.pdf", samplePDF, http.StatusNotFound},
	} {
		if code, out := e.upload(tok, c.field, c.file, c.body, "", ""); code != c.code || out["error"] == nil {
			t.Errorf("%s = %d %v, want %d", c.name, code, out, c.code)
		}
	}
	code, out := e.upload(tok, "cv", "..\\..\\h\u202efdp.\u200b exe\r\n", samplePDF, "", "")
	if name, _ := out["name"].(string); code != http.StatusCreated || strings.ContainsAny(name, "\\/\r\n\u202e\u200b") || !strings.HasSuffix(name, ".pdf") {
		t.Errorf("cleaned name = %d %v", code, out)
	}
	mine := e.stored(e.viewer, "cv", "a.pdf", samplePDF)
	other := e.stored(e.viewer, "id2", "a.pdf", samplePDF)
	for name, body := range map[string]string{
		"an old tab sends the name":       `"cv":"a.pdf"`,
		"a file sent for another field":   fmt.Sprintf(`"cv":[%q]`, other),
		"a file that does not exist":      `"cv":["0123456789abcdef0123456789abcdef"]`,
		"one good file beside a bad one":  fmt.Sprintf(`"cv":[%q,%q]`, mine, other),
		"six files":                       `"cv":["` + strings.Repeat(mine+`","`, 5) + mine + `"]`,
		"the same file in two questions ": fmt.Sprintf(`"cv":[%q],"id2":[%q]`, mine, mine),
	} {
		code, out := e.post(tok, e.body(body), "")
		if fields, _ := out["fields"].(map[string]any); code != http.StatusBadRequest || fields["cv"] == nil && fields["id2"] == nil {
			t.Errorf("%s = %d %v", name, code, out)
		}
	}
	if code, _ := e.sendFile(e.a, mine); code != http.StatusBadRequest {
		t.Errorf("another person's upload = %d", code)
	}
	if n := e.form().Sys.Count; n != 0 {
		t.Fatalf("%d responses stored", n)
	}
	if code, _, _ := e.download(e.owner, mine); code != http.StatusNotFound {
		t.Errorf("a file nobody sent is readable: %d", code)
	}
	var wg sync.WaitGroup
	codes := make([]int, 4)
	for i := range codes {
		wg.Add(1)
		go func() { defer wg.Done(); codes[i], _ = e.sendFile(e.viewer, mine) }()
	}
	wg.Wait()
	made := 0
	for _, c := range codes {
		if c == http.StatusCreated {
			made++
		}
	}
	if made != 1 {
		t.Errorf("one file went into %d responses: %v", made, codes)
	}
}

func TestFormFileCanBeTakenBackBeforeSending(t *testing.T) {
	e := newFileEnv(t)
	id := e.stored(e.viewer, "cv", "a.pdf", samplePDF)
	drop := func(u auth.User) int {
		req := httptest.NewRequest(http.MethodPost, "http://"+contentHost+"/t/"+e.liveTok(u.ID)+"/_live/form-file-drop", strings.NewReader(`{"id":"`+id+`"}`))
		w := httptest.NewRecorder()
		e.app().handler.ServeHTTP(w, req)
		return w.Code
	}
	if drop(e.a); !e.onDisk(id) {
		t.Fatal("someone else removed it")
	}
	if code := drop(e.viewer); code != http.StatusOK || e.onDisk(id) {
		t.Fatalf("drop = %d, still there: %v", code, e.onDisk(id))
	}
	if code, _ := e.sendFile(e.viewer, id); code != http.StatusBadRequest {
		t.Errorf("a removed file was sent: %d", code)
	}
	sent := e.sent(e.viewer, "b.pdf", samplePDF)
	id = sent
	if drop(e.viewer); !e.onDisk(sent) {
		t.Error("a sent file was removed by its sender")
	}
}

func TestFormFilesOverThePublicLink(t *testing.T) {
	e := newFileEnv(t)
	if _, err := e.app().pages.EnablePublicLink(e.ctx, e.owner, e.page.ID); err != nil {
		t.Fatal(err)
	}
	gen, err := e.app().pages.PublicLinkGen(e.ctx, e.page.ID)
	e.ok(err)
	tok := e.publicTok(gen)
	e.settings(`{"public":1}`)
	e.fields(`{"cv":{"at":"az1","type":"file","label":"Hồ sơ","required":1}}`)
	if code, _ := e.upload(tok, "cv", "a.pdf", samplePDF, visitA, "192.0.2.1"); code != http.StatusForbidden {
		t.Fatalf("upload with files off = %d", code)
	}
	if code, out := e.post(tok, e.answers("K", "Kỹ thuật"), "192.0.2.1"); code != http.StatusCreated {
		t.Fatalf("a required file question that is off blocks visitors: %d %v", code, out)
	}
	e.settings(`{"files":1}`)
	if code, _ := e.post(tok, e.answers("K", "Kỹ thuật"), "192.0.2.1"); code != http.StatusBadRequest {
		t.Errorf("required file left out = %d", code)
	}
	if code, _ := e.upload(tok, "cv", "a.pdf", samplePDF, "short", "192.0.2.1"); code != http.StatusBadRequest {
		t.Errorf("upload without a visit = %d", code)
	}
	code, out := e.upload(tok, "cv", "a.pdf", samplePDF, visitA, "192.0.2.1")
	if code != http.StatusCreated {
		t.Fatalf("upload = %d %v", code, out)
	}
	id := out["id"].(string)
	e.ok(e.app().pages.SetPublicLinkOptions(e.ctx, e.owner, e.page.ID, pages.LinkUpdate{OpensAt: time.Now().Add(time.Hour)}))
	waitGen, err := e.app().pages.PublicLinkGen(e.ctx, e.page.ID)
	e.ok(err)
	waiting := e.publicTok(waitGen)
	if code, _ := e.upload(waiting, "cv", "b.pdf", samplePDF, visitA, "192.0.2.8"); code != http.StatusForbidden {
		t.Errorf("upload before the opening time = %d", code)
	}
	if code, _ := e.post(waiting, e.answers("Sớm", "Kỹ thuật"), "192.0.2.8"); code != http.StatusForbidden {
		t.Errorf("answer before the opening time = %d", code)
	}
	early := httptest.NewRecorder()
	e.app().handler.ServeHTTP(early, httptest.NewRequest(http.MethodPost, "http://"+contentHost+"/t/"+waiting+"/_live/form-file-drop", strings.NewReader(`{"id":"`+id+`","visit":"`+visitA+`"}`)))
	if early.Code != http.StatusForbidden || !e.onDisk(id) {
		t.Errorf("dropping a file before the opening time = %d", early.Code)
	}
	e.ok(e.app().pages.SetPublicLinkOptions(e.ctx, e.owner, e.page.ID, pages.LinkUpdate{}))
	gen, err = e.app().pages.PublicLinkGen(e.ctx, e.page.ID)
	e.ok(err)
	tok = e.publicTok(gen)
	send := func(visit, ip string) int {
		base := strings.TrimSuffix(e.body(fmt.Sprintf(`"cv":[%q]`, id)), "}")
		code, _ := e.post(tok, base+fmt.Sprintf(`,"visit":%q}`, visit), ip)
		return code
	}
	if code := send(visitB, "192.0.2.2"); code != http.StatusBadRequest {
		t.Errorf("another visitor used the file: %d", code)
	}
	if code := send(visitA, "192.0.2.3"); code != http.StatusCreated {
		t.Errorf("own file = %d", code)
	}
	if code, _, _ := e.download(e.owner, id); code != http.StatusOK {
		t.Errorf("owner = %d", code)
	}
	for _, path := range []string{"_ff/" + id, "_att/1", "form-files/" + id} {
		w := httptest.NewRecorder()
		e.app().handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://"+contentHost+"/t/"+tok+"/"+path, nil))
		if w.Code == http.StatusOK {
			t.Errorf("the public link serves %s", path)
		}
	}
	var visit string
	e.ok(e.db.QueryRow(`SELECT visit FROM form_files WHERE id = ?`, id).Scan(&visit))
	if strings.Contains(visit, "aaaa") {
		t.Error("the visit secret is stored as it is")
	}
	last := 0
	for range 40 {
		if last, _ = e.upload(tok, "cv", "a.pdf", samplePDF, visitA, "192.0.2.50"); last == http.StatusTooManyRequests {
			break
		}
	}
	if last != http.StatusTooManyRequests {
		t.Error("no limit per address")
	}
	e.exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 200)
		INSERT INTO form_files(id, form_id, field_id, uploader_id, visit, name, size, content_type, created_at)
		SELECT printf('%032x', i), ?, 'cv', 0, 'x', 'a', 1, 'application/pdf', ? FROM n`, e.page.ID, time.Now().Unix())
	if code, _ := e.upload(tok, "cv", "a.pdf", samplePDF, visitA, "192.0.2.51"); code != http.StatusTooManyRequests {
		t.Errorf("past the day limit of the form = %d", code)
	}
	if code, out := e.upload(e.liveTok(e.viewer.ID), "cv", "a.pdf", samplePDF, "", ""); code != http.StatusCreated {
		t.Errorf("visitors used up the limit of members: %d %v", code, out)
	}
}

func TestFormFileFollowsTheApprovalSteps(t *testing.T) {
	e := newFileEnv(t)
	e.flow(false, step(form.ModeAny, e.a), step(form.ModeAny, e.b))
	id := e.stored(e.viewer, "cv", "cv.pdf", samplePDF)
	code, out := e.sendFile(e.viewer, id)
	rid, _ := out["approval"].(float64)
	if code != http.StatusCreated || rid == 0 {
		t.Fatalf("submit = %d %v", code, out)
	}
	opens := func(u auth.User, want int) {
		t.Helper()
		if code, _, _ := e.download(u, id); code != want {
			t.Errorf("%s = %d, want %d", u.Email, code, want)
		}
	}
	opens(e.viewer, http.StatusOK)
	opens(e.a, http.StatusOK)
	opens(e.b, http.StatusNotFound)
	opens(e.member("c@example.com"), http.StatusNotFound)
	e.ok(e.decide(e.a, int64(rid), 1, form.StatusApproved))
	opens(e.b, http.StatusOK)
	page := e.get(e.b, fmt.Sprintf("/approvals/%d", int64(rid)))
	if !strings.Contains(page.Body.String(), `href="/form-files/`+id+`"`) {
		t.Error("the request page has no link to the file")
	}
	for _, a := range e.state(int64(rid)).Answers {
		if a.ID == "cv" && (a.Text() != "cv.pdf" || len(a.Files) != 1 || a.Files[0].ID != id) {
			t.Errorf("answer = %+v", a)
		}
	}
	if !strings.Contains(e.rows(), "/form-files/"+id) {
		t.Errorf("sheet = %q", e.rows())
	}
	e.exec(`DELETE FROM live_records WHERE page_id = ? AND coll = 'rows'`, e.sheetID())
	e.exec(`DELETE FROM live_snapshots WHERE page_id = ?`, e.sheetID())
	e.age()
	e.sweep()
	if !e.onDisk(id) {
		t.Error("a file of an approval request was swept")
	}
	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.page.ID, e.a.Email, pages.RoleView))
	e.ok(e.app().pages.RemoveShare(e.ctx, e.owner, e.page.ID, e.a.Email))
	opens(e.a, http.StatusNotFound)
}

func (e fileEnv) deleteRow(n int) {
	e.t.Helper()
	k := 0
	_, err := e.app().liveSrv.Update(e.ctx, e.owner.ID, e.sheetID(), sheet.Kind.Name, 100, func(_ int64, recs []live.Record) ([]live.Op, error) {
		return sheet.Expand(sheet.Load(recs), []sheet.A1Op{{DeleteRows: &sheet.Span{At: n}}}, func() string { k++; return fmt.Sprint("t", k) })
	})
	e.ok(err)
}

func TestFormFileSweepKeepsWhatCanComeBack(t *testing.T) {
	e := newFileEnv(t)
	unsent := e.stored(e.viewer, "cv", "u.pdf", samplePDF)
	id := e.sent(e.viewer, "cv.pdf", samplePDF)
	e.sweep()
	if !e.onDisk(unsent) || !e.onDisk(id) {
		t.Fatal("a young file was swept")
	}
	e.age()
	e.sweep()
	if e.onDisk(unsent) || !e.onDisk(id) {
		t.Fatalf("unsent kept %v, sent kept %v", e.onDisk(unsent), e.onDisk(id))
	}
	e.deleteRow(2)
	if strings.Contains(e.rows(), "cv.pdf") {
		t.Fatal("the row is still there")
	}
	e.age()
	e.sweep()
	if !e.onDisk(id) {
		t.Fatal("undo would bring back a row without its file")
	}
	e.exec(`DELETE FROM live_records WHERE page_id = ? AND data LIKE '%cv.pdf%'`, e.sheetID())
	snaps, err := e.app().liveSrv.History(e.ctx, e.owner.ID, e.sheetID())
	if err != nil || len(snaps) == 0 {
		t.Fatalf("snapshots = %v, %v", snaps, err)
	}
	e.age()
	e.sweep()
	if !e.onDisk(id) {
		t.Fatal("a file in a snapshot was swept")
	}
	if _, err := e.app().liveSrv.Restore(e.ctx, e.owner.ID, e.sheetID(), snaps[len(snaps)-1].ID); err != nil {
		t.Fatal(err)
	}
	if code, _, _ := e.download(e.owner, id); !strings.Contains(e.rows(), "cv.pdf") || code != http.StatusOK {
		t.Fatalf("after the restore: rows %q, file %d", e.rows(), code)
	}
	e.exec(`DELETE FROM live_records WHERE page_id = ? AND data LIKE '%cv.pdf%'`, e.sheetID())
	e.exec(`DELETE FROM live_snapshots WHERE page_id = ?`, e.sheetID())
	e.sweep()
	if !e.onDisk(id) {
		t.Fatal("swept within a day of the last time it was seen")
	}
	for range 2 {
		e.age()
		e.sweep()
	}
	if code, _, _ := e.download(e.owner, id); e.onDisk(id) || code != http.StatusNotFound {
		t.Errorf("a file nothing refers to is still there: %d", code)
	}
}

func TestFormFilesCountForTheOwnerAndGoWithTheForm(t *testing.T) {
	e := newFileEnv(t)
	before, err := e.app().pages.Usage(e.ctx, e.owner.ID)
	e.ok(err)
	id := e.stored(e.viewer, "cv", "cv.pdf", samplePDF)
	after, err := e.app().pages.Usage(e.ctx, e.owner.ID)
	if err != nil || after != before+int64(len(samplePDF)) {
		t.Fatalf("usage %d then %d, %v", before, after, err)
	}
	e.exec(`INSERT INTO user_quotas(user_id, max_bytes) VALUES (?, ?)`, e.owner.ID, after+5)
	if code, out := e.upload(e.liveTok(e.viewer.ID), "cv", "b.pdf", samplePDF, "", ""); code != http.StatusForbidden || strings.Contains(fmt.Sprint(out["error"]), "KB") {
		t.Errorf("over the owner's limit = %d %v", code, out)
	}
	e.exec(`DELETE FROM user_quotas`)
	e.ok(e.app().pages.Delete(e.ctx, e.owner, e.page.ID))
	if code, _ := e.upload(e.liveTok(e.viewer.ID), "cv", "b.pdf", samplePDF, "", ""); code != http.StatusForbidden {
		t.Errorf("upload to a form in the trash = %d", code)
	}
	if _, err := e.app().pages.PurgeTrash(e.ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var left int
	if err := e.db.QueryRow(`SELECT count(*) FROM form_files`).Scan(&left); err != nil || left != 0 || e.onDisk(id) {
		t.Errorf("%d rows left, file there: %v, %v", left, e.onDisk(id), err)
	}
}

func TestCopyOfTheAnswerSheetDoesNotOpenItsFiles(t *testing.T) {
	e := newFileEnv(t)
	id := e.sent(e.viewer, "cv.pdf", samplePDF)
	copyOf, err := e.app().pages.Create(e.ctx, e.a, "Bản chép", []pages.File{{Path: "index.html", Data: []byte(sheetShell(e.t, e))}})
	e.ok(err)
	_, recs, err := e.app().liveSrv.TemplateRecords(e.ctx, e.owner.ID, e.sheetID())
	e.ok(err)
	if _, err := e.app().liveSrv.Fill(e.ctx, e.a.ID, copyOf.ID, recs); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(e.snapshot(copyOf.ID)); !strings.Contains(string(b), id) {
		t.Fatal("the copy has no trace of the file, so this proves nothing")
	}
	if code, _, _ := e.download(e.a, id); code != http.StatusNotFound {
		t.Errorf("the reader of a copy opened the file: %d", code)
	}
	if w := e.get(e.a, "/a/"+copyOf.ID+"/form-files"); w.Code != http.StatusNotFound {
		t.Errorf("the copy has a file list: %d", w.Code)
	}
}

func sheetShell(t *testing.T, e fileEnv) string {
	t.Helper()
	files, err := e.app().pages.ReadFiles(e.ctx, e.owner, e.sheetID(), 1)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.Path == "index.html" {
			return string(f.Data)
		}
	}
	t.Fatal("no index.html")
	return ""
}

func TestFormServerDecidesWhatWasAsked(t *testing.T) {
	e := newFileEnv(t)
	name := e.field("Họ và tên")
	e.fields(fmt.Sprintf(`{"why":{"at":"az3","type":"text","label":"Vì sao","required":1,"show":{"if":[{"q":%q,"op":"is","v":"Bình"}]}},
		"brk":{"at":"az4","type":"heading","label":"Trang hai","page":1}}`, name))
	var seen []map[string]json.RawMessage
	e.app().forms.OnResponse(func(_ string, _ int64, a map[string]json.RawMessage) { seen = append(seen, a) })
	id := e.stored(e.viewer, "cv", "cv.pdf", samplePDF)
	tok := e.liveTok(e.viewer.ID)
	if code, out := e.post(tok, e.body(fmt.Sprintf(`"why":"lén lút","brk":"x","cv":[%q]`, id)), ""); code != http.StatusCreated {
		t.Fatalf("submit = %d %v", code, out)
	}
	if strings.Contains(e.rows(), "lén lút") || strings.Contains(e.rows(), "Trang hai") {
		t.Errorf("sheet = %q", e.rows())
	}
	if len(seen) != 1 || seen[0]["why"] != nil || string(seen[0]["cv"]) != `["cv.pdf"]` || string(seen[0][name]) != `"An"` {
		t.Errorf("handed to automations: %s", seen)
	}
	body := fmt.Sprintf(`{"answers":{%q:"Bình",%q:"Kỹ thuật"}}`, name, e.field("Bạn làm ở bộ phận nào?"))
	code, out := e.post(tok, body, "")
	if fields, _ := out["fields"].(map[string]any); code != http.StatusBadRequest || fields["why"] == nil || len(seen) != 1 {
		t.Errorf("a shown required question was not asked for: %d %v", code, out)
	}
	e.flow(false, step(form.ModeAny, e.a))
	rid := e.send(e.viewer)
	for _, a := range e.state(rid).Answers {
		if a.ID == "why" {
			t.Error("the approver is shown a question that was not asked")
		}
	}
}

func (e fileEnv) claimed(id string) bool {
	e.t.Helper()
	var on bool
	e.ok(e.db.QueryRow(`SELECT claimed_at IS NOT NULL FROM form_files WHERE id = ?`, id).Scan(&on))
	return on
}

func TestFormFileCanBeSentAgainAfterAFailedWrite(t *testing.T) {
	e := newFileEnv(t)
	id := e.stored(e.viewer, "cv", "cv.pdf", samplePDF)
	e.exec(`CREATE TRIGGER broken BEFORE INSERT ON live_records WHEN NEW.page_id = '` + e.sheetID() + `' BEGIN SELECT RAISE(ABORT, 'disk'); END`)
	if code, _ := e.sendFile(e.viewer, id); code != http.StatusInternalServerError || e.claimed(id) {
		t.Fatalf("failed write = %d, still claimed: %v", code, e.claimed(id))
	}
	e.exec(`DROP TRIGGER broken`)
	if code, out := e.sendFile(e.viewer, id); code != http.StatusCreated || !e.claimed(id) {
		t.Fatalf("second try = %d %v", code, out)
	}
}

func TestFormFileKindIsCheckedAgainOnSubmit(t *testing.T) {
	e := newFileEnv(t)
	id := e.stored(e.viewer, "cv", "cv.pdf", samplePDF)
	e.fields(`{"cv":{"at":"az1","type":"file","label":"Hồ sơ","kinds":["zip"]}}`)
	code, out := e.sendFile(e.viewer, id)
	if fields, _ := out["fields"].(map[string]any); code != http.StatusBadRequest || fields["cv"] == nil || e.claimed(id) {
		t.Errorf("a PDF for a question that now takes ZIP = %d %v, claimed %v", code, out, e.claimed(id))
	}
}

func TestSeveralFilesInOneAnswer(t *testing.T) {
	e := newFileEnv(t)
	first, second := e.stored(e.viewer, "cv", "a.pdf", samplePDF), e.stored(e.viewer, "cv", "b.txt", "hai")
	if code, out := e.post(e.liveTok(e.viewer.ID), e.body(fmt.Sprintf(`"cv":[%q,%q]`, first, second)), ""); code != http.StatusCreated {
		t.Fatalf("submit = %d %v", code, out)
	}
	for id, want := range map[string]string{first: samplePDF, second: "hai"} {
		if code, body, _ := e.download(e.owner, id); code != http.StatusOK || body != want || !strings.Contains(e.rows(), id) {
			t.Errorf("%s = %d %q", id, code, body)
		}
	}
}

func TestSweepRemovesStrayFilesFromDisk(t *testing.T) {
	e := newFileEnv(t)
	id := e.sent(e.viewer, "cv.pdf", samplePDF)
	stray := strings.Repeat("0", 32)
	old := time.Now().Add(-48 * time.Hour)
	if err := os.WriteFile(e.path(stray), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.sweep()
	if !e.onDisk(stray) {
		t.Fatal("a file that may still be arriving was removed")
	}
	for _, f := range []string{id, stray} {
		e.ok(os.Chtimes(e.path(f), old, old))
	}
	e.sweep()
	if e.onDisk(stray) || !e.onDisk(id) {
		t.Errorf("stray kept %v, sent kept %v", e.onDisk(stray), e.onDisk(id))
	}
}

func (e fileEnv) listed(u auth.User, id string) bool {
	e.t.Helper()
	return strings.Contains(e.get(u, "/a/"+e.sheetID()+"/form-files").Body.String(), "/form-files/"+id)
}

func (e fileEnv) readable(u auth.User, id string, want bool) {
	e.t.Helper()
	code, _, _ := e.download(u, id)
	if got := e.listed(u, id); (code == http.StatusOK) != want || got != want {
		e.t.Errorf("%s: download %d, listed %v, want readable %v", u.Email, code, got, want)
	}
}

func TestFileOfADeletedRowIsClosedUntilTheRowIsBack(t *testing.T) {
	e := newFileEnv(t)
	id, kept := e.sent(e.viewer, "cv.pdf", samplePDF), e.sent(e.viewer, "khac.pdf", samplePDF)
	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.sheetID(), e.a.Email, pages.RoleView))
	link := e.get(e.a, "/form-files/"+id).Header().Get("Location")
	e.readable(e.a, id, true)

	before := e.snapshot(e.sheetID())
	e.deleteRow(2)
	for _, u := range []auth.User{e.owner, e.a} {
		e.readable(u, id, false)
		e.readable(u, kept, true)
	}
	w := httptest.NewRecorder()
	e.app().handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, link, nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("a link from before the row was deleted = %d", w.Code)
	}
	if !e.onDisk(id) {
		t.Fatal("the file is gone from disk, so undo cannot bring it back")
	}

	e.undo(before)
	e.readable(e.a, id, true)

	e.deleteRow(2)
	e.readable(e.a, id, false)
	snaps, err := e.app().liveSrv.History(e.ctx, e.owner.ID, e.sheetID())
	if err != nil || len(snaps) == 0 {
		t.Fatalf("snapshots = %v, %v", snaps, err)
	}
	if _, err := e.app().liveSrv.Restore(e.ctx, e.owner.ID, e.sheetID(), snaps[0].ID); err != nil {
		t.Fatal(err)
	}
	e.readable(e.a, id, true)
}

func (e fileEnv) undo(before []live.Record) {
	e.t.Helper()
	was := map[string]json.RawMessage{}
	for _, r := range before {
		was[r.Coll+"/"+r.ID] = r.Data
	}
	var ops []live.Op
	for _, r := range e.snapshot(e.sheetID()) {
		if old, ok := was[r.Coll+"/"+r.ID]; ok && string(old) != string(r.Data) {
			ops = append(ops, live.Op{Op: "set", Coll: r.Coll, ID: r.ID, Data: old})
		}
	}
	if len(ops) == 0 {
		e.t.Fatal("nothing to undo")
	}
	_, err := e.app().liveSrv.Update(e.ctx, e.owner.ID, e.sheetID(), sheet.Kind.Name, 100, func(int64, []live.Record) ([]live.Op, error) { return ops, nil })
	e.ok(err)
}

func TestApprovalKeepsAFileOpenAfterItsRowIsDeleted(t *testing.T) {
	e := newFileEnv(t)
	e.flow(false, step(form.ModeAny, e.a), step(form.ModeAny, e.b))
	id := e.sent(e.viewer, "cv.pdf", samplePDF)
	reader := e.member("reader@example.com")
	e.ok(e.app().pages.SetShare(e.ctx, e.owner, e.sheetID(), reader.Email, pages.RoleView))
	e.readable(reader, id, true)
	e.deleteRow(2)
	for u, want := range map[auth.User]int{e.viewer: http.StatusOK, e.a: http.StatusOK, e.owner: http.StatusOK, e.b: http.StatusNotFound, reader: http.StatusNotFound} {
		if code, _, _ := e.download(u, id); code != want {
			t.Errorf("%s = %d, want %d", u.Email, code, want)
		}
	}
	if e.listed(e.owner, id) {
		t.Error("the list shows a file of a deleted row")
	}
}

func TestAForgedEmptyListIsNoAnswerOnAFormWithSteps(t *testing.T) {
	e := newFileEnv(t)
	e.fields(`{"cv":{"at":"az1","type":"file","label":"Hồ sơ","required":1}}`)
	e.flow(false, step(form.ModeAny, e.a))
	code, out := e.post(e.liveTok(e.viewer.ID), e.body(`"cv":[ ]`), "")
	if fields, _ := out["fields"].(map[string]any); code != http.StatusBadRequest || fields["cv"] == nil {
		t.Errorf("submit = %d %v", code, out)
	}
	if n := e.form().Sys.Count; n != 0 {
		t.Errorf("%d responses counted", n)
	}
}

func TestFilesFollowARequestTheSheetRefused(t *testing.T) {
	for _, stays := range []bool{true, false} {
		e := newFileEnv(t)
		e.flow(false, step(form.ModeAny, e.a))
		id := e.stored(e.viewer, "cv", "cv.pdf", samplePDF)
		if stays {
			e.exec(`CREATE TRIGGER stays BEFORE DELETE ON form_requests BEGIN SELECT RAISE(ABORT, 'disk'); END`)
		}
		e.fillSheet()
		if code, out := e.sendFile(e.viewer, id); code < 400 {
			t.Fatalf("submit = %d %v", code, out)
		}
		if e.claimed(id) != stays {
			t.Errorf("request stays %v, file sent %v", stays, e.claimed(id))
		}
		if code, _, _ := e.download(e.a, id); (code == http.StatusOK) != stays {
			t.Errorf("request stays %v, its approver = %d", stays, code)
		}
	}
}

func TestSenderLearnsWhichAnswersWereLeftOut(t *testing.T) {
	e := newFileEnv(t)
	e.fields(fmt.Sprintf(`{"why":{"at":"az3","type":"text","label":"Vì sao","show":{"if":[{"q":%q,"op":"is","v":"Bình"}]}}}`, e.field("Họ và tên")))
	tok := e.liveTok(e.viewer.ID)
	code, out := e.post(tok, e.body(`"why":"lý do"`), "")
	if text := fmt.Sprint(out["confirm"]); code != http.StatusCreated || !strings.Contains(text, "“Vì sao”") {
		t.Errorf("reply = %d %v", code, out)
	}
	code, out = e.post(tok, e.body(`"why":" "`), "")
	if text := fmt.Sprint(out["confirm"]); code != http.StatusCreated || strings.Contains(text, "Vì sao") {
		t.Errorf("an empty answer is reported: %d %v", code, out)
	}
}

func TestSweepWaitsADayAfterAFileWasFirstMissed(t *testing.T) {
	e := newFileEnv(t)
	id := e.sent(e.viewer, "cv.pdf", samplePDF)
	var row, data string
	e.ok(e.db.QueryRow(`SELECT id, data FROM live_records WHERE page_id = ? AND data LIKE '%cv.pdf%'`, e.sheetID()).Scan(&row, &data))
	clear := func() {
		e.exec(`DELETE FROM live_snapshots WHERE page_id = ?`, e.sheetID())
		e.exec(`UPDATE live_records SET data = replace(data, ?, '') WHERE page_id = ?`, id, e.sheetID())
	}
	e.age()
	clear()
	e.sweep()
	e.sweep()
	if !e.onDisk(id) {
		t.Fatal("deleted at the first check that missed it")
	}
	e.exec(`UPDATE live_records SET data = ? WHERE page_id = ? AND id = ?`, data, e.sheetID(), row)
	e.age()
	e.sweep()
	clear()
	e.age()
	e.sweep()
	if !e.onDisk(id) {
		t.Fatal("an earlier miss counted although the file was back in between")
	}
	e.age()
	e.sweep()
	if e.onDisk(id) {
		t.Error("still there a day after it was first missed")
	}
}

func (e fileEnv) fillSheet() {
	e.exec(`UPDATE live_stores SET bytes = 100000000 WHERE page_id = ?`, e.sheetID())
}
