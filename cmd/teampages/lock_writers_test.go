package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"teampages/internal/agenda"
	"teampages/internal/apikey"
	"teampages/internal/auth"
	"teampages/internal/content"
	"teampages/internal/db"
	"teampages/internal/live"
	"teampages/internal/live/dashboard"
	livedb "teampages/internal/live/db"
	"teampages/internal/live/design"
	"teampages/internal/live/doc"
	"teampages/internal/live/form"
	"teampages/internal/live/sheet"
	"teampages/internal/live/tasks"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

type lockEnv struct {
	*testing.T
	a     app
	db    *sql.DB
	key   []byte
	owner auth.User
	web   user
	full  string
	clips string
	mcp   *mcp.ClientSession
}

func newLockEnv(t *testing.T) *lockEnv {
	t.Helper()
	a, cfg := newTestApp(t)
	ctx := context.Background()
	e := &lockEnv{T: t, a: a, key: cfg.SigningKey, web: signIn(t, a.handler, a.store, cfg.SigningKey, "owner@example.com")}
	d, err := db.Open(filepath.Join(cfg.DataDir, "app.db"))
	e.must(err)
	t.Cleanup(func() { d.Close() })
	e.db, e.owner = d, mustUser(t, a, "owner@example.com")
	keys := apikey.NewService(d, a.store, time.Now)
	e.full, _, err = keys.CreateScoped(ctx, e.owner.ID, "full", apikey.ScopeFull)
	e.must(err)
	e.clips, _, err = keys.CreateScoped(ctx, e.owner.ID, "clips", apikey.ScopeClips)
	e.must(err)
	srv := httptest.NewServer(a.handler)
	t.Cleanup(srv.Close)
	e.mcp, err = mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).
		Connect(ctx, &mcp.StreamableClientTransport{Endpoint: srv.URL + "/mcp", HTTPClient: &http.Client{Transport: keyTransport(e.full)}}, nil)
	e.must(err)
	t.Cleanup(func() { e.mcp.Close() })
	return e
}

func (e *lockEnv) must(err error) {
	e.Helper()
	if err != nil {
		e.Fatal(err)
	}
}

func (e *lockEnv) page(kind, seed string) string {
	e.Helper()
	files := []pages.File{{Path: "index.html", Data: []byte("<p>một</p>")}}
	if kind != "" {
		var b []byte
		if seed != "" {
			b = []byte(seed)
		}
		files = templates.Shell(kind, "Trang", b)
	}
	p, err := e.a.pages.Create(context.Background(), e.owner, "Trang", files)
	e.must(err)
	if kind != "" {
		_, err = e.a.liveSrv.View(context.Background(), e.owner.ID, p.ID, kind)
		e.must(err)
	}
	return p.ID
}

func (e *lockEnv) twoVersions() string {
	id := e.page("", "")
	_, err := e.a.pages.NewVersion(context.Background(), e.owner, id, 1, []pages.File{{Path: "index.html", Data: []byte("<p>hai</p>")}}, nil)
	e.must(err)
	return id
}

func (e *lockEnv) attachment(id string) int64 {
	x, err := e.a.pages.AddAttachment(context.Background(), e.owner, id, "a.pdf", strings.NewReader("%PDF-1.4\n"))
	e.must(err)
	return x.ID
}

func (e *lockEnv) snapshotOf(id string) int64 {
	blocks := func(text string) {
		_, err := e.a.liveSrv.Write(context.Background(), e.owner.ID, id, []live.Op{{Op: "set", Coll: "elements", ID: "e" + text,
			Data: json.RawMessage(`{"type":"note","x":0,"y":0,"w":100,"h":100,"text":"` + text + `"}`)}})
		e.must(err)
	}
	blocks("mot")
	res, err := e.db.Exec(`UPDATE live_snapshots SET created_at = created_at - 3600 WHERE page_id = ?`, id)
	e.must(err)
	_ = res
	blocks("hai")
	snaps, err := e.a.liveSrv.History(context.Background(), e.owner.ID, id)
	e.must(err)
	if len(snaps) == 0 {
		e.Fatal("no snapshot to restore")
	}
	return snaps[0].ID
}

func (e *lockEnv) source(id string) {
	_, err := e.db.Exec(`INSERT INTO page_data_sources(page_id, name, data_source_id, title, properties, created_at) VALUES (?, 'viec', 'x', 'Việc', '[]', 1)`, id)
	e.must(err)
}

func answer(code int, body string) string {
	if code < 300 || code == http.StatusSeeOther {
		return ""
	}
	return fmt.Sprintf("%d %s", code, body)
}

func (e *lockEnv) post(path string, v url.Values) string {
	w := e.web.form(path, v)
	return answer(w.Code, w.Body.String())
}

func (e *lockEnv) upload(path string, call func(body *bytes.Buffer, ctype string) *httptest.ResponseRecorder, field, name, data string, values map[string]string) string {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range values {
		e.must(mw.WriteField(k, v))
	}
	fw, err := mw.CreateFormFile(field, name)
	e.must(err)
	_, err = fw.Write([]byte(data))
	e.must(err)
	e.must(mw.Close())
	w := call(&b, mw.FormDataContentType())
	return answer(w.Code, w.Body.String())
}

func (e *lockEnv) webUpload(path, field, name, data string, values map[string]string) string {
	return e.upload(path, func(b *bytes.Buffer, ctype string) *httptest.ResponseRecorder {
		return e.web.do(http.MethodPost, path, b, ctype)
	}, field, name, data, values)
}

func (e *lockEnv) apiUpload(path, field, name, data string, values map[string]string) string {
	return e.upload(path, func(b *bytes.Buffer, ctype string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, b)
		r.Host = appHost
		r.Header.Set("Content-Type", ctype)
		r.Header.Set("Authorization", "Bearer "+e.full)
		w := httptest.NewRecorder()
		e.a.handler.ServeHTTP(w, r)
		return w
	}, field, name, data, values)
}

func (e *lockEnv) api(method, path, body string) string {
	return answer(bearerCall(e.T, e.a, appHost, method, path, e.full, body))
}

func (e *lockEnv) clip(body string) string {
	return answer(bearerCall(e.T, e.a, appHost, http.MethodPost, "/api/v1/clips", e.clips, body))
}

func (e *lockEnv) tool(name, args string) string {
	res, err := e.mcp.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: json.RawMessage(args)})
	if err != nil {
		return err.Error()
	}
	if !res.IsError {
		return ""
	}
	b, err := json.Marshal(res.Content)
	e.must(err)
	return string(b)
}

func (e *lockEnv) live(id, route, body string) string {
	tok := content.SignLive(e.key, content.LiveToken{PageID: id, UserID: e.owner.ID, Exp: time.Now().Add(time.Hour), Shell: true})
	r := httptest.NewRequest(http.MethodPost, "/t/"+tok+"/_live/"+route, strings.NewReader(body))
	r.Host = contentHost
	w := httptest.NewRecorder()
	e.a.handler.ServeHTTP(w, r)
	return answer(w.Code, w.Body.String())
}

func (e *lockEnv) said(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (e *lockEnv) contentOf(id string) string {
	e.Helper()
	var title, version, versions, records, files, sources, key string
	e.must(e.db.QueryRow(`SELECT title, current_version FROM pages WHERE id = ?`, id).Scan(&title, &version))
	e.must(e.db.QueryRow(`SELECT group_concat(version) FROM page_versions WHERE page_id = ?`, id).Scan(&versions))
	e.must(e.db.QueryRow(`SELECT coalesce(group_concat(coll || '/' || id || '=' || CASE WHEN deleted THEN '-' ELSE data END, x'0a'), '')
		FROM (SELECT * FROM live_records WHERE page_id = ? AND NOT (coll = 'settings' AND id = 'sys') ORDER BY coll, id)`, id).Scan(&records))
	e.must(e.db.QueryRow(`SELECT coalesce(group_concat(id), '') FROM attachments WHERE page_id = ?`, id).Scan(&files))
	e.must(e.db.QueryRow(`SELECT coalesce(group_concat(name), '') FROM page_data_sources WHERE page_id = ?`, id).Scan(&sources))
	e.must(e.db.QueryRow(`SELECT coalesce((SELECT is_on || answers FROM form_quizzes WHERE form_id = ?), '')`, id).Scan(&key))
	return strings.Join([]string{title, version, versions, records, files, sources, key}, "|")
}

type lockedWriter struct {
	name  string
	sites []string
	make  func(e *lockEnv) (page string, write func() string)
}

const (
	docSeed   = `{"markdown":"một"}`
	tasksSeed = `{"columns":[{"title":"Cần làm"},{"title":"Xong"}],"cards":[{"column":0,"title":"A"}]}`
	pdf       = "%PDF-1.4\n"
)

func on(kind, seed string, write func(e *lockEnv, id string) string) func(e *lockEnv) (string, func() string) {
	return func(e *lockEnv) (string, func() string) {
		id := e.page(kind, seed)
		return id, func() string { return write(e, id) }
	}
}

const quizJSON = `"on":true,"pass":50,"tries":0,"reveal":"pass","rev":0,"questions":[{"id":"f9","points":2,"right":["đúng"]}]`

func quizForm(write func(e *lockEnv, id string) string) func(e *lockEnv) (string, func() string) {
	return func(e *lockEnv) (string, func() string) {
		id := e.page(form.Kind.Name, "")
		e.accepted(e.live(id, "ops", `{"client":"c","ops":[{"op":"set","coll":"fields","id":"f9","data":{"type":"text","label":"Mới","at":"a9"}}]}`))
		e.must(e.a.forms.Sync(context.Background(), id))
		return id, func() string { return write(e, id) }
	}
}

func browser(kind, seed, op string) lockedWriter {
	return lockedWriter{"browser edit of a " + kind, []string{"internal/live/http.go ops"},
		on(kind, seed, func(e *lockEnv, id string) string { return e.live(id, "ops", `{"client":"c","ops":[`+op+`]}`) })}
}

func tool(name, site, kind, seed, ops string) lockedWriter {
	return lockedWriter{"MCP " + name, []string{site}, on(kind, seed, func(e *lockEnv, id string) string {
		return e.tool(name, `{"id":"`+id+`","ops":[`+ops+`]}`)
	})}
}

var contentWriters = []lockedWriter{
	browser("board", "", `{"op":"set","coll":"elements","id":"n1","data":{"type":"note","x":0,"y":0,"w":100,"h":100,"text":"a"}}`),
	browser(sheet.Kind.Name, "", `{"op":"set","coll":"tabs","id":"t9","data":{"name":"Mới","at":"a9"}}`),
	browser(design.Kind.Name, "", `{"op":"set","coll":"artboards","id":"b9","data":{"name":"Khung","kind":"web","x":0,"y":0,"w":300,"h":300}}`),
	browser(doc.Kind.Name, docSeed, `{"op":"set","coll":"blocks","id":"b9","data":{"type":"paragraph","at":"a9","runs":[{"t":"chữ do AI viết"}]}}`),
	browser(tasks.Kind.Name, tasksSeed, `{"op":"set","coll":"columns","id":"c9","data":{"title":"Mới","at":"a9"}}`),
	browser(livedb.Kind.Name, "", `{"op":"set","coll":"props","id":"p9","data":{"name":"Mới","type":"text","at":"a9"}}`),
	browser(form.Kind.Name, "", `{"op":"set","coll":"fields","id":"f9","data":{"type":"text","label":"Mới","at":"a9"}}`),
	browser(dashboard.Kind.Name, "", `{"op":"set","coll":"cards","id":"k9","data":{"type":"text","title":"Mới","x":0,"y":0,"w":4,"h":2}}`),
	{"browser suggestion on a doc", []string{"internal/live/http.go ops"}, on(doc.Kind.Name, docSeed, func(e *lockEnv, id string) string {
		return e.live(id, "ops", `{"client":"c","ops":[{"op":"set","coll":"blocks","id":"s9","data":{"type":"paragraph","at":"a9","runs":[{"t":"đề xuất","s":"s1","k":"+"}]}}]}`)
	})},
	{"browser import into a sheet", []string{"internal/live/import.go importFile"}, func(e *lockEnv) (string, func() string) {
		id := e.page(sheet.Kind.Name, "")
		file := e.web.do(http.MethodGet, "/a/"+id+"/export.xlsx", nil, "")
		if file.Code != http.StatusOK {
			e.Fatalf("export = %d", file.Code)
		}
		return id, func() string { return e.live(id, "import", file.Body.String()) }
	}},
	{"browser publish of a private draft", []string{"internal/live/draft_http.go draftPost"}, func(e *lockEnv) (string, func() string) {
		return e.draft(func(id string) string { return e.live(id, "draft/publish", `{}`) })
	}},
	{"MCP publish of a private draft", []string{"internal/mcpserver/doc_draft.go docDraft"}, func(e *lockEnv) (string, func() string) {
		return e.draft(func(id string) string { return e.tool("doc_draft", `{"id":"`+id+`","action":"publish"}`) })
	}},

	{"web new version", []string{"internal/web/pages.go newVersion"}, on("", "", func(e *lockEnv, id string) string {
		return e.webUpload("/a/"+id+"/versions", "files", "index.html", "<p>hai</p>", map[string]string{"base_version": "1"})
	})},
	{"web version restore", []string{"internal/web/versions.go restoreVersion", "internal/pages/versions.go RestoreVersion"}, func(e *lockEnv) (string, func() string) {
		id := e.twoVersions()
		return id, func() string { return e.post("/a/"+id+"/versions/1/restore", nil) }
	}},
	{"web version deletion", []string{"internal/web/versions.go deleteVersion"}, func(e *lockEnv) (string, func() string) {
		id := e.twoVersions()
		return id, func() string { return e.post("/a/"+id+"/versions/1/delete", nil) }
	}},
	{"web deletion of old versions", []string{"internal/web/versions.go deleteVersion"}, func(e *lockEnv) (string, func() string) {
		id := e.twoVersions()
		return id, func() string { return e.post("/a/"+id+"/versions/delete-old", nil) }
	}},
	{"web title", []string{"internal/web/pages.go rename"}, on("", "", func(e *lockEnv, id string) string {
		return e.post("/a/"+id+"/rename", url.Values{"title": {"Tên mới"}})
	})},
	{"web tick of a card in My work", []string{"internal/agenda/tick.go write"}, func(e *lockEnv) (string, func() string) { return e.myWork(agenda.KindCard, false) }},
	{"web undo of a card in My work", []string{"internal/agenda/tick.go write"}, func(e *lockEnv) (string, func() string) { return e.myWork(agenda.KindCard, true) }},
	{"web tick of a document task in My work", []string{"internal/agenda/tick.go write"}, func(e *lockEnv) (string, func() string) { return e.myWork(agenda.KindTask, false) }},
	{"web undo of a document task in My work", []string{"internal/agenda/tick.go write"}, func(e *lockEnv) (string, func() string) { return e.myWork(agenda.KindTask, true) }},
	{"web history restore", []string{"internal/web/history.go restoreSnapshot"}, func(e *lockEnv) (string, func() string) {
		id := e.page("board", "")
		sid := e.snapshotOf(id)
		return id, func() string { return e.post(fmt.Sprintf("/a/%s/history/%d/restore", id, sid), nil) }
	}},
	{"web attachment", []string{"internal/web/attachments.go upload"}, on("", "", func(e *lockEnv, id string) string {
		return e.webUpload("/a/"+id+"/attachments", "file", "a.pdf", pdf, nil)
	})},
	{"web attachment removal", []string{"internal/web/attachments.go remove"}, func(e *lockEnv) (string, func() string) {
		id := e.page("", "")
		aid := e.attachment(id)
		return id, func() string { return e.post(fmt.Sprintf("/a/%s/attachments/%d/delete", id, aid), nil) }
	}},
	{"web data source removal", []string{"internal/web/datasources.go removeDataSource"}, func(e *lockEnv) (string, func() string) {
		id := e.page("", "")
		e.source(id)
		return id, func() string { return e.post("/a/"+id+"/data-sources/delete", url.Values{"name": {"viec"}}) }
	}},

	{"API new version", []string{"internal/api/pages.go newVersion"}, on("", "", func(e *lockEnv, id string) string {
		return e.apiUpload("/api/v1/pages/"+id+"/versions", "files", "index.html", "<p>hai</p>", map[string]string{"base_version": "1"})
	})},
	{"API version restore", []string{"internal/api/pages.go restoreVersion"}, func(e *lockEnv) (string, func() string) {
		id := e.twoVersions()
		return id, func() string { return e.api("POST", "/api/v1/pages/"+id+"/versions/1/restore", "") }
	}},
	{"API title", []string{"internal/api/pages.go renamePage"}, on("", "", func(e *lockEnv, id string) string {
		return e.api("PATCH", "/api/v1/pages/"+id, `{"title":"Tên mới"}`)
	})},
	{"API history restore", []string{"internal/api/history.go liveRestore"}, func(e *lockEnv) (string, func() string) {
		id := e.page("board", "")
		sid := e.snapshotOf(id)
		return id, func() string { return e.api("POST", fmt.Sprintf("/api/v1/pages/%s/history/%d/restore", id, sid), "") }
	}},
	{"API attachment", []string{"internal/api/attachments.go addAttachment"}, on("", "", func(e *lockEnv, id string) string {
		return e.apiUpload("/api/v1/pages/"+id+"/attachments", "file", "a.pdf", pdf, nil)
	})},
	{"API attachment removal", []string{"internal/api/attachments.go deleteAttachment"}, func(e *lockEnv) (string, func() string) {
		id := e.page("", "")
		aid := e.attachment(id)
		return id, func() string { return e.api("DELETE", fmt.Sprintf("/api/v1/pages/%s/attachments/%d", id, aid), "") }
	}},
	{"API clip into a doc", []string{"internal/api/clips.go appendClipBlocks"}, on(doc.Kind.Name, docSeed, func(e *lockEnv, id string) string {
		return e.clip(`{"target":"` + id + `","markdown":"cắt từ web"}`)
	})},
	{"API picture into a board", []string{"internal/api/clips.go addBoardImage"}, on("board", "", func(e *lockEnv, id string) string {
		return e.clip(`{"target":"` + id + `","image":"` + onePixel + `"}`)
	})},
	{"API card done", []string{"internal/api/quickactions.go markCardDone"}, on(tasks.Kind.Name, tasksSeed, func(e *lockEnv, id string) string {
		return e.api("POST", "/api/v1/pages/"+id+"/tasks/cards/card1/done", "")
	})},

	{"web answer key", []string{"internal/web/quiz.go save"}, quizForm(func(e *lockEnv, id string) string {
		return e.post("/a/"+id+"/quiz", url.Values{"on": {"1"}, "pass": {"50"}, "reveal": {"pass"}, "rev": {"0"}, "points_f9": {"2"}, "text_f9": {"đúng"}})
	})},
	{"API answer key", []string{"internal/api/quiz.go saveQuiz"}, quizForm(func(e *lockEnv, id string) string {
		return e.api("PUT", "/api/v1/pages/"+id+"/quiz", `{`+quizJSON+`}`)
	})},
	{"MCP answer key", []string{"internal/mcpserver/quiz.go quizWrite"}, quizForm(func(e *lockEnv, id string) string {
		return e.tool("quiz_write", `{"id":"`+id+`",`+quizJSON+`}`)
	})},

	{"MCP update", []string{"internal/mcpserver/server.go update"}, on("", "", func(e *lockEnv, id string) string {
		return e.tool("update", `{"id":"`+id+`","base_version":1,"files":[{"path":"index.html","content":"<p>hai</p>"}]}`)
	})},
	{"MCP version restore", []string{"internal/mcpserver/manage.go restoreVersion"}, func(e *lockEnv) (string, func() string) {
		id := e.twoVersions()
		return id, func() string { return e.tool("restore_version", `{"id":"`+id+`","version":1}`) }
	}},
	{"MCP title", []string{"internal/mcpserver/manage.go rename"}, on("", "", func(e *lockEnv, id string) string {
		return e.tool("rename", `{"id":"`+id+`","title":"Tên mới"}`)
	})},
	{"MCP history restore", []string{"internal/mcpserver/history.go liveRestore"}, func(e *lockEnv) (string, func() string) {
		id := e.page("board", "")
		sid := e.snapshotOf(id)
		return id, func() string { return e.tool("live_restore", fmt.Sprintf(`{"id":%q,"snapshot":%d}`, id, sid)) }
	}},
	{"MCP attachment", []string{"internal/mcpserver/attachments.go attachmentWrite"}, on("", "", func(e *lockEnv, id string) string {
		return e.tool("attachment_write", `{"id":"`+id+`","action":"upload","name":"a.pdf","data_base64":"`+base64.StdEncoding.EncodeToString([]byte(pdf))+`"}`)
	})},
	{"MCP attachment removal", []string{"internal/mcpserver/attachments.go attachmentWrite"}, func(e *lockEnv) (string, func() string) {
		id := e.page("", "")
		aid := e.attachment(id)
		return id, func() string {
			return e.tool("attachment_write", fmt.Sprintf(`{"id":%q,"action":"delete","attachment_id":%d}`, id, aid))
		}
	}},
	{"MCP data sources", []string{"internal/mcpserver/server.go setDataSources"}, func(e *lockEnv) (string, func() string) {
		id := e.page("", "")
		e.source(id)
		return id, func() string { return e.tool("set_data_sources", `{"page_id":"`+id+`","sources":[]}`) }
	}},
	tool("board_write", "internal/mcpserver/server.go boardWrite", "board", "", `{"op":"set","coll":"elements","id":"n1","data":{"type":"note","x":0,"y":0,"w":100,"h":100,"text":"a"}}`),
	tool("sheet_write", "internal/mcpserver/server.go sheetWrite", sheet.Kind.Name, "", `{"set":"B2","input":"x"}`),
	tool("design_write", "internal/mcpserver/design.go designWrite", design.Kind.Name, "", `{"add":{"name":"Khung","html":"<p>x</p>"}}`),
	tool("doc_write", "internal/mcpserver/doc.go docWrite", doc.Kind.Name, docSeed, `{"insert":{"type":"paragraph","text":"thêm"}}`),
	tool("tasks_write", "internal/mcpserver/tasks.go tasksWrite", tasks.Kind.Name, tasksSeed, `{"add_column":{"title":"Mới"}}`),
	tool("db_write", "internal/mcpserver/db.go dbWrite", livedb.Kind.Name, "", `{"add_row":{"title":"Mới"}}`),
	tool("form_write", "internal/mcpserver/form.go formWrite", form.Kind.Name, "", `{"add_field":{"type":"text","label":"Mới"}}`),
	tool("dashboard_write", "internal/mcpserver/dashboard.go dashboardWrite", dashboard.Kind.Name, "", `{"add_card":{"type":"text","title":"Mới","text":"a"}}`),
}

const onePixel = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

func (e *lockEnv) draft(publish func(id string) string) (string, func() string) {
	id := e.page(doc.Kind.Name, docSeed)
	for _, args := range []string{`"action":"start"`, `"action":"write","ops":[{"insert":{"type":"paragraph","text":"trong nháp"}}]`} {
		if msg := e.tool("doc_draft", `{"id":"`+id+`",`+args+`}`); msg != "" {
			e.Fatal(msg)
		}
	}
	return id, func() string { return publish(id) }
}

func (e *lockEnv) myWork(kind string, undo bool) (string, func() string) {
	e.Helper()
	var id, item string
	if kind == agenda.KindCard {
		id, item = e.page(tasks.Kind.Name, tasksSeed), "card1"
		e.accepted(e.live(id, "ops", fmt.Sprintf(`{"ops":[{"op":"patch","coll":"cards","id":"card1","fields":{"assignees":[%d]}}]}`, e.owner.ID)))
	} else {
		id, item = e.page(doc.Kind.Name, docSeed), "b9"
		e.accepted(e.live(id, "ops", fmt.Sprintf(`{"ops":[{"op":"set","coll":"blocks","id":"b9","data":{"type":"check","at":"a9","runs":[{"t":"gọi"}],"who":%d}}]}`, e.owner.ID)))
	}
	place := func() (column, at string) {
		e.must(e.db.QueryRow(`SELECT coalesce(json_extract(data, '$.column'), ''), json_extract(data, '$.at') FROM live_records WHERE page_id = ? AND id = ?`, id, item).Scan(&column, &at))
		return column, at
	}
	v := url.Values{"kind": {kind}, "page": {id}, "id": {item}}
	if !undo {
		return id, func() string { return e.post("/my-work/done", v) }
	}
	column, at := place()
	e.accepted(e.post("/my-work/done", v))
	doneColumn, doneAt := place()
	v.Set("column", column)
	v.Set("at", at)
	v.Set("done_column", doneColumn)
	v.Set("done_at", doneAt)
	return id, func() string { return e.post("/my-work/undo", v) }
}

func (e *lockEnv) accepted(answer string) {
	e.Helper()
	if answer != "" {
		e.Fatal(answer)
	}
}

type commentWriter struct {
	kind, seed, content, comment string
	field                        string
	tool, args, toolContent      string
}

var commentWriters = []commentWriter{
	{"board", "", `{"op":"set","coll":"elements","id":"n1","data":{"type":"note","x":0,"y":0,"w":100,"h":100,"text":"a"}}`,
		`{"x":0.5,"y":0.5,"el":"n1","text":"góp ý"}`, `"type":"note"`, "", "", ""},
	{design.Kind.Name, "", `{"op":"set","coll":"artboards","id":"n1","data":{"name":"Khung","kind":"web","x":0,"y":0,"w":300,"h":300}}`,
		`{"board":"n1","x":0.5,"y":0.5,"text":"góp ý"}`, `"html":"<p>x</p>"`,
		"design_write", `{"comment":{"artboard":"n1","x":0.5,"y":0.5,"text":"từ MCP"}}`, `{"add":{"name":"Khung","html":"<p>x</p>"}}`},
	{doc.Kind.Name, docSeed, `{"op":"set","coll":"blocks","id":"n1","data":{"type":"paragraph","at":"a9","runs":[{"t":"chữ"}]}}`,
		`{"block":"n1","text":"góp ý"}`, `"runs":[{"t":"khác"}]`,
		"doc_write", `{"comment":{"block":"n1","text":"từ MCP"}}`, `{"insert":{"type":"paragraph","text":"thêm"}}`},
	{tasks.Kind.Name, tasksSeed, `{"op":"set","coll":"cards","id":"n1","data":{"title":"B","column":"c1","at":"a9"}}`,
		`{"card":"n1","text":"góp ý"}`, `"title":"khác"`,
		"tasks_write", `{"comment":{"card":"n1","text":"từ MCP"}}`, `{"add_column":{"title":"Mới"}}`},
	{livedb.Kind.Name, "", `{"op":"set","coll":"rows","id":"n1","data":{"title":"Dòng","at":"a9"}}`,
		`{"row":"n1","text":"góp ý"}`, `"title":"khác"`,
		"db_write", `{"comment":{"row":"n1","text":"từ MCP"}}`, `{"add_row":{"title":"Mới"}}`},
}

func (e *lockEnv) recordsOf(id, coll string) (comments, rest string) {
	e.Helper()
	const list = `SELECT coalesce(group_concat(coll || '/' || id || '=' || CASE WHEN deleted THEN '-' ELSE data END, x'0a'), '') FROM (SELECT * FROM live_records WHERE page_id = ? AND (coll = ?) = ? ORDER BY coll, id)`
	e.must(e.db.QueryRow(list, id, coll, 1).Scan(&comments))
	e.must(e.db.QueryRow(list, id, coll, 0).Scan(&rest))
	return comments, rest
}

func TestPinnedCommentsGoOnWhileThePageIsLocked(t *testing.T) {
	e := newLockEnv(t)
	for _, w := range commentWriters {
		t.Run(w.kind, func(t *testing.T) {
			e := *e
			e.T = t
			id := e.page(w.kind, w.seed)
			send := func(ops ...string) string { return e.live(id, "ops", `{"ops":[`+strings.Join(ops, ",")+`]}`) }
			set := func(id, data string) string {
				return `{"op":"set","coll":"comments","id":"` + id + `","data":` + data + `}`
			}
			patch := func(fields string) string {
				return `{"op":"patch","coll":"comments","id":"c1","fields":{` + fields + `}}`
			}
			if msg := send(w.content); msg != "" {
				t.Fatal(msg)
			}
			_, content := e.recordsOf(id, "comments")
			e.must(e.a.pages.Lock(context.Background(), e.owner, id))
			goesOn := func(name, msg, holds string) {
				t.Helper()
				if comments, rest := e.recordsOf(id, "comments"); msg != "" || !strings.Contains(comments, holds) || rest != content {
					t.Errorf("%s said %q; comments %s\ncontent %s", name, msg, comments, rest)
				}
			}
			refused := func(name, why string, write func() string) {
				t.Helper()
				before, _ := e.recordsOf(id, "comments")
				msg := write()
				if comments, rest := e.recordsOf(id, "comments"); !strings.Contains(msg, why) || comments != before || rest != content {
					t.Errorf("%s said %q; comments %s\ncontent %s", name, msg, comments, rest)
				}
			}
			goesOn("a comment", send(set("c1", w.comment)), "góp ý")
			goesOn("a reaction", send(patch(fmt.Sprintf(`"re":{"👍":[%d]}`, e.owner.ID))), "👍")
			goesOn("resolving", send(patch(`"resolved":1`)), `"resolved":1`)
			for name, ops := range map[string][]string{
				"content alone":              {w.content},
				"a comment before content":   {set("c2", w.comment), w.content},
				"a comment after content":    {w.content, set("c2", w.comment)},
				"bad field in a new comment": {set("c2", strings.TrimSuffix(w.comment, "}")+","+w.field+"}")},
				"bad field patched into one": {patch(w.field)},
				"a comment that is reworded": {patch(`"text":"khác"`)},
			} {
				why := "chốt"
				if strings.HasPrefix(name, "bad field") {
					why = "không được hỗ trợ"
				}
				refused(name, why, func() string { return send(ops...) })
			}
			goesOn("deleting", send(patch(`"gone":1`)), `"gone":1`)
			if w.tool == "" {
				return
			}
			call := func(ops string) string { return e.tool(w.tool, `{"id":"`+id+`","ops":[`+ops+`]}`) }
			refused("MCP with content", "chốt", func() string { return call(w.args + "," + w.toolContent) })
			goesOn("a comment by MCP", call(w.args), "từ MCP")
		})
	}
}

var writersTestedElsewhere = map[string]string{
	"internal/web/approvals.go saveSteps":        "cmd/teampages/lock_test.go TestAnAnswerTakenBeforeTheFormWasLockedIsStillFinished",
	"internal/web/quiz.go remark":                "cmd/teampages/quiz_test.go TestQuizOnALockedFormOrSheet",
	"internal/web/quiz.go mark":                  "cmd/teampages/quiz_test.go TestQuizOnALockedFormOrSheet",
	"internal/api/quiz.go remarkQuiz":            "cmd/teampages/quiz_test.go TestQuizOnALockedFormOrSheet",
	"internal/api/quiz.go markQuiz":              "cmd/teampages/quiz_test.go TestQuizOnALockedFormOrSheet",
	"internal/mcpserver/quiz.go quizMark":        "cmd/teampages/quiz_test.go TestQuizOnALockedFormOrSheet",
	"internal/web/datasources.go addDataSource":  "internal/livedata/lock_test.go TestDataSourcesOfALockedPageStay",
	"internal/live/form/service.go appendRow":    "cmd/teampages/lock_test.go TestALockedFormOrSheetTakesNoAnswers",
	"internal/live/form/mirror.go writeState":    "cmd/teampages/lock_test.go TestAnApprovalWaitsForItsLockedSheet",
	"internal/automations/actions.go createCard": "internal/automations/lock_test.go TestRulesLeaveALockedPageAloneAndLogIt",
	"internal/automations/actions.go editCard":   "internal/automations/lock_test.go TestRulesLeaveALockedPageAloneAndLogIt",
	"internal/automations/actions.go appendRow":  "internal/automations/lock_test.go TestRulesLeaveALockedPageAloneAndLogIt",
	"internal/forges/hooks.go moveMerged":        "internal/forges/lock_test.go TestAMergedPullLeavesALockedBoardAloneAndKeepsTheHook",
	"internal/webhooks/incoming.go appendRow":    "internal/webhooks/lock_test.go TestIncomingIsRefusedByALockedPageAndLogged",
	"internal/webhooks/incoming.go createCard":   "internal/webhooks/lock_test.go TestIncomingIsRefusedByALockedPageAndLogged",
	"cmd/teampages/tasks.go recurTasks":          "cmd/teampages/lock_test.go TestARecurringCardWaitsForTheBoardToBeUnlocked",
	"internal/live/http.go reclaim":              "internal/live/lock_test.go TestWhoWritesWhatOnALockedPage",
	"internal/live/form/service.go writeSys":     "cmd/teampages/lock_test.go TestAnAnswerTakenBeforeTheFormWasLockedIsStillFinished",
	"internal/live/handover.go Handover":         "internal/live/lock_test.go TestHandoverClosesPublicDataOfALockedPage",
	"internal/live/draft.go DraftPublish":        "internal/live/lock_test.go TestADraftOutlivesTheLock",
}

var writersLetThrough = map[string]string{
	"internal/live/design/compact.go Compact":      "drops deleted objects, says nothing new",
	"internal/live/sheet/compact.go Compact":       "drops empty cells, says nothing new",
	"internal/live/tasks/compact.go Compact":       "drops orphans, says nothing new",
	"internal/live/db/compact.go Compact":          "drops orphans, says nothing new",
	"internal/live/doc/compact.go Compact":         "drops orphans, says nothing new",
	"internal/live/board_comments.go CompactBoard": "drops orphans, says nothing new",
	"internal/live/dashboard/pin.go pin":           "notes which cells a card already shows",
	"internal/ai/comments.go ReplyInThread":        "a comment",
	"internal/importer/service.go fixLinks":        "fills a page it has just made",
	"internal/templates/team.go Create":            "fills a page it has just made",
	"internal/live/copy.go CopyPage":               "fills a page it has just made",
	"internal/dailyreport/document.go makePage":    "fills a page it has just made",
	"internal/live/guest.go addGuestComment":       "a comment",
	"internal/web/audit.go exportAll":              "writes a zip, not a page",
	"internal/live/board.go commitSeed":            "stores what the version already shows",
	"internal/live/board.go seedCurrent":           "stores what the version already shows",
	"internal/live/board.go livePage":              "stores what the version already shows",
	"internal/live/draft.go DraftStart":            "stores what the version already shows",
	"internal/live/form/service.go sync":           "stores what the version already shows",
	"internal/live/handover.go SeedPages":          "stores what the version already shows",
	"internal/live/targets.go refs":                "stores what the version already shows",
}

var writersGoThrough = map[string]string{
	"internal/live/store.go apply":       "every live write ends in applyIn, which reads the lock",
	"internal/live/edit.go Update":       "the way the API, MCP and history writers above take",
	"internal/live/edit.go commitIfSeq":  "every live write ends in applyIn, which reads the lock",
	"internal/live/edit.go lockedEdit":   "every live write ends in applyIn, which reads the lock",
	"internal/live/http.go commit":       "every live write ends in applyIn, which reads the lock",
	"internal/live/http.go lockedCommit": "every live write ends in applyIn, which reads the lock",
	"internal/live/together.go Together": "every live write ends in applyIn, which reads the lock",
	"internal/live/board.go Write":       "the way the board writers above take",
	"internal/live/edit.go editOnce":     "the way the API, MCP and history writers above take",
	"internal/live/edit.go EditAsSystem": "the way the background writers above take",
	"internal/live/bot.go EditAsBot":     "the way the AI's comments take",
	"internal/live/history.go restoreTo": "the way the history restores above take",
	"internal/live/template.go Fill":     "the way the filling of new pages takes",
	"internal/live/lock.go Maintain":     "the way of the upkeep that a lock lets through",
}

func TestEveryContentWriterIsRefusedOnALockedPage(t *testing.T) {
	e := newLockEnv(t)
	for _, w := range contentWriters {
		t.Run(w.name, func(t *testing.T) {
			e := *e
			e.T, e.web.t = t, t
			id, write := w.make(&e)
			before := e.contentOf(id)
			e.must(e.a.pages.Lock(context.Background(), e.owner, id))
			if msg := write(); !strings.Contains(msg, "chốt") {
				t.Errorf("on a locked page it said %q", msg)
			}
			if got := e.contentOf(id); got != before {
				t.Errorf("a locked page changed from\n%s\nto\n%s", before, got)
			}
			e.must(e.a.pages.Unlock(context.Background(), e.owner, id))
			if msg := write(); msg != "" {
				t.Errorf("after unlocking it said %q", msg)
			}
			if e.contentOf(id) == before {
				t.Error("the write changes nothing even on an open page, so it proves nothing")
			}
		})
	}
}

var (
	writerNames = []string{"NewVersion", "RestoreVersion", "DeleteVersion", "DeleteOldVersions", "AddAttachment", "DeleteAttachment", "AddSource", "RemoveSource", "SetSources", "SetFlow", "SaveQuiz", "MarkPaper", "MarkAgain",
		"EditAsSystem", "EditAsBot", "Maintain", "DraftPublish", "commitIfSeq", "applyIn", "commit", "commitAllowed", "SeedIfEmpty"}
	writerArgs  = map[string][]int{"Rename": {4}, "Update": {6}, "Write": {4}, "Restore": {4}, "Fill": {4}, "Apply": {7}, "edit": {6}}
	contentSQL  = regexp.MustCompile(`(?:INSERT\s+INTO|INSERT\s+OR\s+\w+\s+INTO|DELETE\s+FROM|UPDATE)\s+(live_records|page_versions|attachments|page_data_sources|form_flows|form_quizzes)\b|UPDATE\s+pages\s+SET\s(?:[^W]|W[^H])*?\b(?:title|current_version|live_kind)\s*=`)
	contentCode = []string{
		"internal/live/store.go applyIn", "internal/live/store.go PurgeTombstones", "internal/livedata/sources.go RemoveSource",
		"internal/livedata/sources.go replaceSources", "internal/livedata/sources.go insertSource", "internal/live/form/flow.go SetFlow",
		"internal/live/form/quiz_key.go storeKey", "internal/live/form/quiz_key.go followKey", "internal/live/form/quiz_key.go CopyKey", "internal/live/form/quiz_key.go tellStale",
		"internal/pages/service.go NewVersion", "internal/pages/service.go insertVersion", "internal/pages/service.go Rename", "internal/pages/versions.go dropVersions",
		"internal/pages/attachments.go AddAttachment", "internal/pages/attachments.go DeleteAttachment", "internal/pages/handover.go giveAway",
	}
)

func TestNoContentWriterIsMissingFromTheTable(t *testing.T) {
	known := map[string]bool{}
	for _, w := range contentWriters {
		for _, s := range w.sites {
			known[s] = true
		}
	}
	for s, where := range writersTestedElsewhere {
		known[s] = true
		file, name, _ := strings.Cut(where, " ")
		if src, err := os.ReadFile("../../" + file); err != nil || !bytes.Contains(src, []byte("func "+name+"(")) {
			t.Errorf("%s: no test %s", s, where)
		}
	}
	for _, m := range []map[string]string{writersLetThrough, writersGoThrough} {
		for s := range m {
			known[s] = true
		}
	}
	calls, statements := contentSites(t)
	for _, s := range calls {
		if !known[s] {
			t.Errorf("%s writes page content and is not in the table of writers a lock refuses", s)
		}
	}
	for s := range known {
		if !slices.Contains(calls, s) && s != "internal/live/http.go ops" && s != "internal/live/import.go importFile" {
			t.Errorf("%s no longer writes page content", s)
		}
	}
	slices.Sort(contentCode)
	if !slices.Equal(statements, contentCode) {
		t.Errorf("SQL that changes page content is in\n%s\nwant\n%s", strings.Join(statements, "\n"), strings.Join(contentCode, "\n"))
	}
}

func TestOnlyUpkeepPassesALock(t *testing.T) {
	want := []string{"internal/live/board.go commitSeed", "internal/live/handover.go Handover", "internal/live/http.go reclaim", "internal/live/lock.go Maintain"}
	var got []string
	eachGoFile(t, func(path string, file *ast.File) {
		for _, decl := range file.Decls {
			site := path + " " + declName(decl)
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.KeyValueExpr:
					if key, ok := n.Key.(*ast.Ident); ok && key.Name == "Upkeep" {
						got = append(got, site)
					}
				case *ast.AssignStmt:
					for _, to := range n.Lhs {
						if sel, ok := to.(*ast.SelectorExpr); ok && sel.Sel.Name == "Upkeep" {
							got = append(got, site)
						}
					}
				}
				return true
			})
		}
	})
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("a lock lets through the writes of\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestTheSQLPatternFindsContentWrites(t *testing.T) {
	for query, want := range map[string]bool{
		"UPDATE pages SET title = ? WHERE id = ?":                           true,
		"UPDATE pages SET updated_at = ?,\n\ttitle = ? WHERE id = ?":        true,
		"UPDATE pages\n\tSET folder_id = NULL, live_kind = '' WHERE id = ?": true,
		"DELETE\n\tFROM live_records WHERE page_id = ?":                     true,
		"UPDATE pages SET folder_id = ? WHERE title = ?":                    false,
	} {
		if got := contentSQL.MatchString(query); got != want {
			t.Errorf("%q = %v", query, got)
		}
	}
}

func declName(decl ast.Decl) string {
	if fn, ok := decl.(*ast.FuncDecl); ok {
		return fn.Name.Name
	}
	return ""
}

func eachGoFile(t *testing.T, visit func(path string, file *ast.File)) {
	t.Helper()
	for _, root := range []string{"../../internal", "../../cmd"} {
		if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
			if err == nil {
				visit(strings.TrimPrefix(path, "../../"), file)
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func contentSites(t *testing.T) (calls, statements []string) {
	t.Helper()
	eachGoFile(t, func(path string, file *ast.File) {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			site := path + " " + fn.Name.Name
			ast.Inspect(fn, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.SelectorExpr:
					if slices.Contains(writerNames, n.Sel.Name) {
						calls = append(calls, site)
					}
				case *ast.CallExpr:
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok && slices.Contains(writerArgs[sel.Sel.Name], len(n.Args)) {
						calls = append(calls, site)
					}
				case *ast.BasicLit:
					if n.Kind == token.STRING && contentSQL.MatchString(n.Value) {
						statements = append(statements, site)
					}
				}
				return true
			})
		}
	})
	slices.Sort(calls)
	slices.Sort(statements)
	return slices.Compact(calls), slices.Compact(statements)
}
