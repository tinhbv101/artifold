package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"teampages/internal/auth"
	"teampages/internal/db"
	"teampages/internal/live/sheet"
	"teampages/internal/pages"
	"teampages/internal/templates"
)

func seededFiles(kind, seedFile, seed string) []pages.File {
	return append(templates.Shell(kind, "Trang", nil), pages.File{Path: seedFile, Data: []byte(seed)})
}

func fileVersion(t *testing.T, base string, files []pages.File) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if err := mw.WriteField("base_version", base); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		fw, err := mw.CreateFormFile("files", f.Path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(f.Data); err != nil {
			t.Fatal(err)
		}
	}
	mw.Close()
	return &b, mw.FormDataContentType()
}

func TestSeedFromAnEditorSetsNothingOwnerOnly(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	editor, edSess := e.user(t, "editor@example.com")
	secret := e.sheet(t, owner, sheet.A1Op{Set: "A1", Input: 777})
	raw, err := db.Open(filepath.Join(e.cfg.DataDir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close()
	kinds := []struct{ kind, file, seed, kept, protected string }{
		{"form", "form.json", `{"title":"Khảo sát","public":true,"fields":[{"type":"text","label":"Tên"}]}`, `"title":"Khảo sát"`, `"public":1`},
		{"sheet", "sheet.json", `[{"set":"A1","input":5},{"protect":{"range":"A1:A2"}}]`, `"coll":"rows"`, `"coll":"protections"`},
		{"dashboard", "dashboard.json", fmt.Sprintf(`{"settings":{"public":1},"cards":[{"type":"kpi","x":0,"y":0,"w":3,"h":2,"title":"Tổng","by":%d,"source":{"page":%q,"kind":"sheet","range":"A1:A3","agg":"sum"}}]}`, owner.ID, secret.ID),
			`"title":"Tổng"`, `"coll":"settings"`},
	}
	ways := map[string]func(id string, files []pages.File) int{
		"web": func(id string, files []pages.File) int {
			body, ct := fileVersion(t, "1", files)
			return user{t, e.a.handler, e.key, edSess}.do(http.MethodPost, "/a/"+id+"/versions", body, ct).Code
		},
		"API": func(id string, files []pages.File) int {
			body, ct := fileVersion(t, "1", files)
			r := httptest.NewRequest(http.MethodPost, "/api/v1/pages/"+id+"/versions", body)
			r.Host = appHost
			r.Header.Set("Authorization", "Bearer "+edSess)
			r.Header.Set("Content-Type", ct)
			w := httptest.NewRecorder()
			e.a.handler.ServeHTTP(w, r)
			return w.Code
		},
	}
	open := func(u auth.User, page, kind string) string {
		t.Helper()
		if _, err := e.a.liveSrv.View(ctx, u.ID, page, kind); err != nil {
			t.Fatal(err)
		}
		return e.records(t, page)
	}
	for _, k := range kinds {
		files := seededFiles(k.kind, k.file, k.seed)
		for way, publish := range ways {
			p := e.page(t, owner, "Trang", ordinaryPage()...)
			e.share(t, owner, p.ID, editor, pages.RoleEdit)
			if code := publish(p.ID, files); code >= 400 {
				t.Fatalf("%s %s = %d", way, k.kind, code)
			}
			got := open(owner, p.ID, k.kind)
			if strings.Contains(got, k.protected) || !strings.Contains(got, k.kept) {
				t.Errorf("%s %s seeded by an editor, opened by the owner: %s", way, k.kind, got)
			}
			if strings.Contains(got, secret.ID) || strings.Contains(got, fmt.Sprintf(`"by":%d`, owner.ID)) {
				t.Errorf("%s %s seed is bound for the owner: %s", way, k.kind, got)
			}
			var by int64
			if err := raw.QueryRow(`SELECT updated_by FROM live_records WHERE page_id = ? AND seq = 1 LIMIT 1`, p.ID).Scan(&by); err != nil || by != editor.ID {
				t.Errorf("%s %s seed is attributed to %d %v, want the editor", way, k.kind, by, err)
			}
		}
		if k.kind == "dashboard" {
			continue
		}
		mine := e.page(t, owner, "Trang", files...)
		e.share(t, owner, mine.ID, editor, pages.RoleEdit)
		if got := open(editor, mine.ID, k.kind); !strings.Contains(got, k.protected) {
			t.Errorf("the owner's own %s seed lost its setting: %s", k.kind, got)
		}
	}
}

func TestSeedFollowsWhoPublishedTheVersion(t *testing.T) {
	e := newClaimEnv(t)
	ctx := context.Background()
	owner, _ := e.user(t, "owner@example.com")
	editor, _ := e.user(t, "editor@example.com")
	files := seededFiles("sheet", "sheet.json", `[{"set":"A1","input":5},{"protect":{"range":"A1:A2"}}]`)
	p := e.page(t, owner, "Trang", ordinaryPage()...)
	e.share(t, owner, p.ID, editor, pages.RoleEdit)
	if _, err := e.a.pages.NewVersion(ctx, editor, p.ID, 1, files, nil); err != nil {
		t.Fatal(err)
	}
	v, err := e.a.liveSrv.Peek(ctx, owner.ID, p.ID, "sheet")
	if b, _ := json.Marshal(v.Records); err != nil || strings.Contains(string(b), "protections") {
		t.Errorf("peek at an editor's seed = %s %v", b, err)
	}
	if _, err := e.a.pages.NewVersion(ctx, owner, p.ID, 2, files, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.a.liveSrv.View(ctx, editor.ID, p.ID, "sheet"); err != nil {
		t.Fatal(err)
	}
	if got := e.records(t, p.ID); !strings.Contains(got, "protections") {
		t.Errorf("the owner's published seed lost its protection: %s", got)
	}
}
